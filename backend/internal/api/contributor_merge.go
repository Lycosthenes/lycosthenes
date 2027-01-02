package api

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"biliup-clip/backend/internal/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 旧密钥只失效，不授予目标身份的任何权限。标记与贡献迁移、审计在同一事务内提交。
func retiredKey(uid string) string { return "retired_contributor_" + uid }

func (s *Server) retiredContributor(uid string) (bool, error) {
	var n int64
	err := s.db.Model(&model.AppSetting{}).Where("key = ?", retiredKey(uid)).Count(&n).Error
	return n != 0, err
}

// 两个监听端口共享同一把锁，防止写请求在检查旧身份后与合并交错。
func (s *Server) contributorWriteGuard(c *gin.Context) {
	path := strings.TrimPrefix(c.FullPath(), "/api/v1/")
	// 等级和封禁变更与其他写操作互斥，避免旧贡献者快照覆盖刚撤回的权限。
	if c.Request.Method != http.MethodGet && (strings.HasPrefix(path, "admin/contributors/:") || strings.HasPrefix(path, "admin/ip-clusters/") || strings.HasSuffix(path, "/revert")) {
		s.contributorWrites.Lock()
		defer s.contributorWrites.Unlock()
		c.Next()
		return
	}
	if c.Request.Method == http.MethodGet || path == "admin/contributors/merge" {
		return
	}
	community := path == "identity/bind" || path == "guestbook" || strings.HasPrefix(path, "segments") ||
		strings.HasPrefix(path, "feedback") || strings.HasPrefix(path, "unconfirmed-") || strings.HasSuffix(path, "/adopt")
	if !community && !strings.HasPrefix(path, "admin/contributors/") && !strings.HasPrefix(path, "admin/ip-clusters/") &&
		!strings.HasPrefix(path, "admin/feedback/") && !strings.HasPrefix(path, "admin/segments/") {
		return
	}
	s.contributorWrites.RLock()
	defer s.contributorWrites.RUnlock()
	if uid := s.extractPublicUserID(c); community && uid != "" {
		retired, err := s.retiredContributor(uid)
		if err != nil {
			c.AbortWithStatusJSON(503, gin.H{"error": "暂时无法核验贡献者身份，请稍后重试"})
			return
		}
		if retired {
			c.AbortWithStatusJSON(409, gin.H{"error": "此身份的贡献已合并，旧密钥已停用。请在身份中心导入或恢复保留的身份。"})
			return
		}
	}
	c.Next()
}

type mergePlan struct {
	Source     string           `json:"source_id"`
	Target     string           `json:"target_id"`
	Counts     map[string]int64 `json:"counts"`
	Reputation int              `json:"reputation"`
	Revision   string           `json:"revision"`
	conflicts  []string
	agreements []uint
}

var contributorReferences = []struct{ table, column, label string }{
	{"segments", "submitter_id", "切片（含回收站）"},
	{"guestbook_messages", "submitter_id", "留言"},
	{"unconfirmed_requests", "submitter_id", "帮认求助"},
	{"unconfirmed_requests", "claimed_by", "求助认领"},
	{"unconfirmed_claim_logs", "submitter_id", "认领记录"},
	{"feedback_reports", "submitter_id", "反馈"},
	{"feedback_reports", "proposed_by", "纠错提议"},
	{"feedback_reports", "resolved_by", "解决反馈"},
	{"segment_votes", "user_id", "切片投票（含自赞）"},
	{"feedback_agreements", "voter_key", "同感"},
}

func refKey(column, id string) string {
	if column == "voter_key" {
		return "u:" + id
	}
	return id
}

func planContributorMerge(tx *gorm.DB, src, dst model.Contributor) (mergePlan, error) {
	a, b := src.UserID, dst.UserID
	p := mergePlan{Source: a, Target: b, Counts: map[string]int64{}, Reputation: src.Reputation + dst.Reputation}
	for _, ref := range contributorReferences {
		var n int64
		if err := tx.Table(ref.table).Where(ref.column+" = ?", refKey(ref.column, a)).Count(&n).Error; err != nil {
			return p, err
		}
		p.Counts[ref.label] = n
	}
	if err := tx.Table("segment_votes v").Joins("JOIN segment_votes t ON t.segment_uuid=v.segment_uuid AND t.user_id=?", b).
		Where("v.user_id=?", a).Order("v.segment_uuid").Pluck("v.segment_uuid", &p.conflicts).Error; err != nil {
		return p, err
	}
	if err := tx.Table("feedback_agreements v").Joins("JOIN feedback_agreements t ON t.feedback_id=v.feedback_id AND t.voter_key=?", "u:"+b).
		Where("v.voter_key=?", "u:"+a).Order("v.feedback_id").Pluck("v.feedback_id", &p.agreements).Error; err != nil {
		return p, err
	}
	p.Counts["重复投票"] = int64(len(p.conflicts))
	p.Counts["重复同感"] = int64(len(p.agreements))
	// 两个身份互投的信誉变化在合并后属于自投。
	var mutual int
	if err := tx.Table("segment_votes v").Joins("JOIN segments s ON s.uuid=v.segment_uuid").
		Where("v.shadow_hidden=? AND ((v.user_id=? AND s.submitter_id=?) OR (v.user_id=? AND s.submitter_id=?))", false, a, b, b, a).
		Select("COALESCE(SUM(v.direction),0)").Scan(&mutual).Error; err != nil {
		return p, err
	}
	p.Reputation -= mutual
	snapshot, err := json.Marshal([]any{src, dst, p, p.conflicts, p.agreements})
	if err != nil {
		return p, err
	}
	p.Revision = fmt.Sprintf("%x", sha256.Sum256(snapshot))
	return p, nil
}

func applyContributorMerge(tx *gorm.DB, p mergePlan, src, dst model.Contributor, actor string) error {
	for _, uuid := range p.conflicts {
		var vote model.SegmentVote
		if err := tx.Where("segment_uuid=? AND user_id=?", uuid, p.Source).First(&vote).Error; err != nil {
			return err
		}
		if err := tx.Delete(&vote).Error; err != nil {
			return err
		}
		var seg model.Segment
		err := tx.Unscoped().Where("uuid=?", uuid).First(&seg).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if seg.SubmitterID != p.Source && seg.SubmitterID != p.Target && !vote.ShadowHidden {
			if err := tx.Model(&model.Contributor{}).Where("user_id=?", seg.SubmitterID).
				UpdateColumn("reputation", gorm.Expr("reputation - ?", vote.Direction)).Error; err != nil {
				return err
			}
		}
		if err := recalcSegmentVotes(tx.Unscoped().Session(&gorm.Session{}), &seg); err != nil {
			return err
		}
	}
	for _, id := range p.agreements {
		if err := tx.Where("feedback_id=? AND voter_key=?", id, "u:"+p.Source).Delete(&model.FeedbackAgreement{}).Error; err != nil {
			return err
		}
		count := tx.Model(&model.FeedbackAgreement{}).Select("count(*)").Where("feedback_id=?", id)
		if err := tx.Model(&model.FeedbackReport{}).Where("id=?", id).UpdateColumn("agree_count", count).Error; err != nil {
			return err
		}
	}
	for _, ref := range contributorReferences {
		if err := tx.Table(ref.table).Where(ref.column+" = ?", refKey(ref.column, p.Source)).
			UpdateColumn(ref.column, refKey(ref.column, p.Target)).Error; err != nil {
			return err
		}
	}
	dst.TotalSegments += src.TotalSegments
	dst.TotalVotes = max(0, dst.TotalVotes+src.TotalVotes-len(p.conflicts))
	dst.Reputation = p.Reputation
	if err := tx.Save(&dst).Error; err != nil {
		return err
	}
	if err := tx.Create(&model.AppSetting{Key: retiredKey(p.Source), Value: p.Target}).Error; err != nil {
		return err
	}
	if err := tx.Delete(&src).Error; err != nil {
		return err
	}
	detail, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return tx.Create(&model.AuditLog{ActorID: actor, Action: "merge_contributors", TargetType: "contributor", TargetID: p.Target, Detail: string(detail)}).Error
}

func (s *Server) contributorMerge(preview bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Source   string `json:"source_id"`
			Target   string `json:"target_id"`
			Revision string `json:"revision"`
			Confirm  bool   `json:"confirm"`
		}
		if c.ShouldBindJSON(&req) != nil || req.Source == "" || req.Target == "" || req.Source == req.Target ||
			(!preview && (!req.Confirm || req.Revision == "")) {
			c.JSON(400, gin.H{"error": "请选择两个不同身份，先预览再确认合并"})
			return
		}
		if !preview {
			s.contributorWrites.Lock()
			defer s.contributorWrites.Unlock()
		}
		var result mergePlan
		var conflict string
		err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
			var users []model.Contributor
			q := tx.Where("user_id IN ?", []string{req.Source, req.Target}).Order("user_id")
			if !preview {
				q = q.Clauses(clause.Locking{Strength: "UPDATE"})
			}
			if err := q.Find(&users).Error; err != nil {
				return err
			}
			if len(users) != 2 {
				return gorm.ErrRecordNotFound
			}
			src, dst := users[0], users[1]
			if src.UserID != req.Source {
				src, dst = dst, src
			}
			switch {
			case src.TrustLevel >= model.TrustModerator || dst.TrustLevel >= model.TrustModerator || src.Shadowbanned || dst.Shadowbanned:
				conflict = "管理者或影封身份不能合并"
			case src.AccountHandleHash != "" || src.EncryptedVault != "" || src.AccountMasked != "":
				conflict = "来源身份已绑定漫游，请保留该身份，避免丢失绑定"
			}
			if conflict != "" {
				return errors.New(conflict)
			}
			var err error
			result, err = planContributorMerge(tx, src, dst)
			if err != nil || preview {
				return err
			}
			if result.Revision != req.Revision {
				conflict = "贡献数据已发生变化，请重新预览"
				return errors.New(conflict)
			}
			actor := s.extractPublicUserID(c)
			if actor == "" {
				actor = "admin-token"
			}
			return applyContributorMerge(tx, result, src, dst, actor)
		})
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(404, gin.H{"error": "贡献者不存在或已经合并"})
		case conflict != "":
			c.JSON(409, gin.H{"error": conflict})
		case err != nil:
			c.JSON(500, gin.H{"error": "合并失败，未提交任何更改"})
		default:
			c.JSON(200, result)
		}
	}
}
