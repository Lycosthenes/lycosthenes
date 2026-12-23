package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	SettingKeySiteReadonlyMode      = "site_readonly_mode"
	SettingKeySiteMinTrustWrite     = "site_min_trust_write"
	SettingKeySiteAnnouncement      = "site_announcement"
	SettingKeySiteAnnouncementLevel = "site_announcement_level"
	SettingKeySiteTitle             = "site_title"
	SettingKeySiteGalleryTitle      = "site_gallery_title"

	DefaultGalleryTitle = "直播游戏陈列馆"
)

type siteRuntimeSettings struct {
	ReadonlyMode      bool   `json:"readonly_mode"`
	MinTrustWrite     int    `json:"min_trust_write"`
	Announcement      string `json:"announcement"`
	AnnouncementLevel string `json:"announcement_level"` // info | warning | success
	GuestbookMode     string `json:"guestbook_mode"`
	SiteTitle         string `json:"site_title"`
	GalleryTitle      string `json:"gallery_title"`
}

func (s *Server) getAppSettingValue(key string) string {
	var row model.AppSetting
	if err := s.db.Where("key = ?", key).First(&row).Error; err != nil {
		return ""
	}
	return strings.TrimSpace(row.Value)
}

func (s *Server) upsertAppSetting(key, val string) error {
	return s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&model.AppSetting{Key: key, Value: val}).Error
}

func (s *Server) loadSiteRuntimeSettings() siteRuntimeSettings {
	readonly := strings.EqualFold(s.getAppSettingValue(SettingKeySiteReadonlyMode), "true")
	minTrust, _ := strconv.Atoi(s.getAppSettingValue(SettingKeySiteMinTrustWrite))
	if minTrust < 0 || minTrust > 2 {
		minTrust = 0
	}
	level := s.getAppSettingValue(SettingKeySiteAnnouncementLevel)
	if level != "warning" && level != "success" {
		level = "info"
	}
	siteTitle := s.getAppSettingValue(SettingKeySiteTitle)
	if siteTitle == "" {
		siteTitle = strings.TrimSpace(s.cfg.TargetUPName)
	}
	if siteTitle == "" {
		siteTitle = "BiliUPVideoClip"
	}
	galleryTitle := s.getAppSettingValue(SettingKeySiteGalleryTitle)
	if galleryTitle == "" {
		if up := strings.TrimSpace(s.cfg.TargetUPName); up != "" && up != "BiliUPVideoClip" {
			galleryTitle = up + " 游戏陈列馆"
		} else {
			galleryTitle = DefaultGalleryTitle
		}
	}
	return siteRuntimeSettings{
		ReadonlyMode:      readonly,
		MinTrustWrite:     minTrust,
		Announcement:      s.getAppSettingValue(SettingKeySiteAnnouncement),
		AnnouncementLevel: level,
		GuestbookMode:     s.getGuestbookMode(),
		SiteTitle:         siteTitle,
		GalleryTitle:      galleryTitle,
	}
}

// checkPublicWriteGate 在公网写操作入口执行站点级只读维护开关与最低信任等级拦截（管理员自动放行）
func (s *Server) checkPublicWriteGate(c *gin.Context, trustLevel int, isAdmin bool) bool {
	if isAdmin {
		return true
	}
	cfg := s.loadSiteRuntimeSettings()
	if cfg.ReadonlyMode {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "站点当前处于只读维护模式，暂时暂停新提交，请稍后再试",
		})
		return false
	}
	if cfg.MinTrustWrite > 0 && trustLevel < cfg.MinTrustWrite {
		c.JSON(http.StatusForbidden, gin.H{
			"error": fmt.Sprintf("站点当前临时开启防刷保护，仅限 Lv.%d 及以上贡献者提交", cfg.MinTrustWrite),
		})
		return false
	}
	return true
}

// GET /api/v1/admin/site-settings
func (s *Server) handleAdminGetSiteSettings(c *gin.Context) {
	c.JSON(http.StatusOK, s.loadSiteRuntimeSettings())
}

// PATCH /api/v1/admin/site-settings
func (s *Server) handleAdminUpdateSiteSettings(c *gin.Context) {
	var req struct {
		ReadonlyMode      *bool   `json:"readonly_mode"`
		MinTrustWrite     *int    `json:"min_trust_write"`
		Announcement      *string `json:"announcement"`
		AnnouncementLevel *string `json:"announcement_level"`
		GuestbookMode     *string `json:"guestbook_mode"`
		SiteTitle         *string `json:"site_title"`
		GalleryTitle      *string `json:"gallery_title"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	changes := make([]string, 0, 7)
	if req.ReadonlyMode != nil {
		val := "false"
		if *req.ReadonlyMode {
			val = "true"
		}
		_ = s.upsertAppSetting(SettingKeySiteReadonlyMode, val)
		changes = append(changes, "readonly="+val)
	}
	if req.MinTrustWrite != nil {
		lv := *req.MinTrustWrite
		if lv < 0 {
			lv = 0
		}
		if lv > 2 {
			lv = 2
		}
		_ = s.upsertAppSetting(SettingKeySiteMinTrustWrite, strconv.Itoa(lv))
		changes = append(changes, fmt.Sprintf("min_trust=%d", lv))
	}
	if req.Announcement != nil {
		txt := strings.TrimSpace(*req.Announcement)
		if len([]rune(txt)) > 200 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "公告内容不能超过 200 字"})
			return
		}
		_ = s.upsertAppSetting(SettingKeySiteAnnouncement, txt)
		changes = append(changes, fmt.Sprintf("announcement_len=%d", len([]rune(txt))))
	}
	if req.AnnouncementLevel != nil {
		lv := strings.TrimSpace(*req.AnnouncementLevel)
		if lv != "info" && lv != "warning" && lv != "success" {
			lv = "info"
		}
		_ = s.upsertAppSetting(SettingKeySiteAnnouncementLevel, lv)
		changes = append(changes, "level="+lv)
	}
	if req.GuestbookMode != nil {
		gm := strings.TrimSpace(*req.GuestbookMode)
		if gm == "open" || gm == "readonly" || gm == "hidden" {
			_ = s.upsertAppSetting(SettingKeyGuestbookMode, gm)
			changes = append(changes, "guestbook="+gm)
		}
	}
	if req.SiteTitle != nil {
		t := strings.TrimSpace(*req.SiteTitle)
		if len([]rune(t)) > 60 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "站点标题不能超过 60 字"})
			return
		}
		_ = s.upsertAppSetting(SettingKeySiteTitle, t)
		changes = append(changes, "site_title="+t)
	}
	if req.GalleryTitle != nil {
		gt := strings.TrimSpace(*req.GalleryTitle)
		if len([]rune(gt)) > 60 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "首页陈列馆标题不能超过 60 字"})
			return
		}
		_ = s.upsertAppSetting(SettingKeySiteGalleryTitle, gt)
		changes = append(changes, "gallery_title="+gt)
	}
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "update_site_settings", "site", "global", strings.Join(changes, " "))
	c.JSON(http.StatusOK, s.loadSiteRuntimeSettings())
}

// ======================= P0-①: 重叠冲突检测与一键裁决 =======================

type conflictSegmentView struct {
	UUID               string  `json:"uuid"`
	SessionID          uint    `json:"session_id"`
	BVID               string  `json:"bvid"`
	StartTime          float64 `json:"start_time"`
	EndTime            float64 `json:"end_time"`
	GameID             uint    `json:"game_id"`
	GameName           string  `json:"game_name"`
	GameColor          string  `json:"game_color"`
	SubTag             string  `json:"sub_tag,omitempty"`
	Note               string  `json:"note,omitempty"`
	SubmitterID        string  `json:"submitter_id"`
	SubmitterNickname  string  `json:"submitter_nickname,omitempty"`
	SubmitterTrust     int     `json:"submitter_trust_level"`
	Upvotes            int     `json:"upvotes"`
	Downvotes          int     `json:"downvotes"`
	Score              int     `json:"score"`
	Locked             bool    `json:"locked"`
	CreatedAt          string  `json:"created_at"`
}

type conflictGroup struct {
	SessionID    uint                  `json:"session_id"`
	StreamDate   string                `json:"stream_date"`
	SessionTitle string                `json:"session_title"`
	PrimaryBVID  string                `json:"primary_bvid"`
	OverlapSec   float64               `json:"overlap_sec"`
	Reason       string                `json:"reason"` // diff_game | diff_subtag | duplicate_user
	Segments     []conflictSegmentView `json:"segments"`
}

func (s *Server) detectOverlapConflicts() ([]conflictGroup, error) {
	var segs []model.Segment
	if err := s.db.Preload("Game").
		Where("shadow_hidden = ? AND score > ?", false, service.HideScoreThreshold).
		Order("session_id ASC, start_time ASC").
		Find(&segs).Error; err != nil {
		return nil, err
	}

	bySess := make(map[uint][]model.Segment)
	userIDs := make(map[string]bool)
	for _, seg := range segs {
		bySess[seg.SessionID] = append(bySess[seg.SessionID], seg)
		userIDs[seg.SubmitterID] = true
	}

	type rawPair struct {
		sid        uint
		overlapSec float64
		reason     string
		segs       []model.Segment
	}
	var rawGroups []rawPair
	conflictSids := make(map[uint]bool)

	for sid, list := range bySess {
		if len(list) < 2 {
			continue
		}
		// 并查集把相互重叠超过 30 秒且存在竞争的片段聚成冲突组
		parent := make([]int, len(list))
		for i := range parent {
			parent[i] = i
		}
		var find func(int) int
		find = func(x int) int {
			if parent[x] != x {
				parent[x] = find(parent[x])
			}
			return parent[x]
		}
		union := func(a, b int) {
			ra, rb := find(a), find(b)
			if ra != rb {
				parent[ra] = rb
			}
		}

		hasConflict := make([]bool, len(list))
		maxOv := make([]float64, len(list))
		pairReason := make([]string, len(list))

		for i := 0; i < len(list); i++ {
			for j := i + 1; j < len(list); j++ {
				a, b := list[i], list[j]
				ovStart := math.Max(a.StartTime, b.StartTime)
				ovEnd := math.Min(a.EndTime, b.EndTime)
				ov := ovEnd - ovStart
				if ov < 30 {
					continue
				}
				ratio := segmentIntervalOverlapRatio(a.StartTime, a.EndTime, b.StartTime, b.EndTime)
				if ratio < 0.25 && ov < 120 {
					continue
				}
				reason := "duplicate_range"
				if a.GameID != b.GameID {
					reason = "diff_game"
				} else if a.SubTag != b.SubTag {
					reason = "diff_subtag"
				}
				union(i, j)
				hasConflict[i] = true
				hasConflict[j] = true
				if ov > maxOv[i] {
					maxOv[i] = ov
					pairReason[i] = reason
				}
				if ov > maxOv[j] {
					maxOv[j] = ov
					pairReason[j] = reason
				}
			}
		}

		clusters := make(map[int][]int)
		for i := range list {
			if !hasConflict[i] {
				continue
			}
			root := find(i)
			clusters[root] = append(clusters[root], i)
		}
		for _, idxs := range clusters {
			if len(idxs) < 2 {
				continue
			}
			conflictSids[sid] = true
			grpSegs := make([]model.Segment, 0, len(idxs))
			bestOv := 0.0
			bestReason := "duplicate_range"
			for _, idx := range idxs {
				grpSegs = append(grpSegs, list[idx])
				if maxOv[idx] > bestOv {
					bestOv = maxOv[idx]
				}
				if pairReason[idx] == "diff_game" {
					bestReason = "diff_game"
				} else if pairReason[idx] == "diff_subtag" && bestReason != "diff_game" {
					bestReason = "diff_subtag"
				}
			}
			rawGroups = append(rawGroups, rawPair{
				sid:        sid,
				overlapSec: math.Round(bestOv),
				reason:     bestReason,
				segs:       grpSegs,
			})
		}
	}

	if len(rawGroups) == 0 {
		return []conflictGroup{}, nil
	}

	sids := make([]uint, 0, len(conflictSids))
	for sid := range conflictSids {
		sids = append(sids, sid)
	}
	var sessions []model.StreamSession
	s.db.Preload("Videos").Where("id IN ?", sids).Find(&sessions)
	sessMap := make(map[uint]model.StreamSession, len(sessions))
	for _, ss := range sessions {
		sessMap[ss.ID] = ss
	}

	uList := make([]string, 0, len(userIDs))
	for u := range userIDs {
		uList = append(uList, u)
	}
	var contribs []model.Contributor
	if len(uList) > 0 {
		s.db.Where("user_id IN ?", uList).Find(&contribs)
	}
	contribMap := make(map[string]model.Contributor, len(contribs))
	for _, ct := range contribs {
		contribMap[ct.UserID] = ct
	}

	out := make([]conflictGroup, 0, len(rawGroups))
	for _, rg := range rawGroups {
		ss := sessMap[rg.sid]
		primaryBV := ""
		for _, v := range ss.Videos {
			if primaryBV == "" || v.SourceType == model.SourceOfficial {
				primaryBV = v.BVID
				if v.SourceType == model.SourceOfficial {
					break
				}
			}
		}
		views := make([]conflictSegmentView, 0, len(rg.segs))
		for _, sg := range rg.segs {
			ct := contribMap[sg.SubmitterID]
			gName := fmt.Sprintf("Game #%d", sg.GameID)
			gColor := "#38bdf8"
			if sg.Game != nil {
				gName = sg.Game.Name
				if sg.Game.Color != "" {
					gColor = sg.Game.Color
				}
			}
			bv := sg.BVID
			if bv == "" {
				bv = primaryBV
			}
			views = append(views, conflictSegmentView{
				UUID:              sg.UUID,
				SessionID:         sg.SessionID,
				BVID:              bv,
				StartTime:         sg.StartTime,
				EndTime:           sg.EndTime,
				GameID:            sg.GameID,
				GameName:          gName,
				GameColor:         gColor,
				SubTag:            sg.SubTag,
				Note:              sg.Note,
				SubmitterID:       sg.SubmitterID,
				SubmitterNickname: ct.Nickname,
				SubmitterTrust:    ct.TrustLevel,
				Upvotes:           sg.Upvotes,
				Downvotes:         sg.Downvotes,
				Score:             sg.Score,
				Locked:            sg.Locked,
				CreatedAt:         sg.CreatedAt.Format(time.RFC3339),
			})
		}
		sort.Slice(views, func(i, j int) bool {
			if views[i].Locked != views[j].Locked {
				return views[i].Locked
			}
			if views[i].Score != views[j].Score {
				return views[i].Score > views[j].Score
			}
			return views[i].StartTime < views[j].StartTime
		})
		out = append(out, conflictGroup{
			SessionID:    rg.sid,
			StreamDate:   ss.StreamDate,
			SessionTitle: ss.Title,
			PrimaryBVID:  primaryBV,
			OverlapSec:   rg.overlapSec,
			Reason:       rg.reason,
			Segments:     views,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].StreamDate != out[j].StreamDate {
			return out[i].StreamDate > out[j].StreamDate
		}
		return out[i].OverlapSec > out[j].OverlapSec
	})
	return out, nil
}

// GET /api/v1/admin/conflicts
func (s *Server) handleAdminListConflicts(c *gin.Context) {
	items, err := s.detectOverlapConflicts()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"items": items,
		"total": len(items),
	})
}

// POST /api/v1/admin/conflicts/resolve
func (s *Server) handleAdminResolveConflict(c *gin.Context) {
	var req struct {
		KeepUUID    string   `json:"keep_uuid"`
		LockKept    bool     `json:"lock_kept"`
		DeleteUUIDs []string `json:"delete_uuids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.KeepUUID = strings.TrimSpace(req.KeepUUID)
	cleanDel := make([]string, 0, len(req.DeleteUUIDs))
	for _, u := range req.DeleteUUIDs {
		u = strings.TrimSpace(u)
		if u != "" && u != req.KeepUUID {
			cleanDel = append(cleanDel, u)
		}
	}
	if req.KeepUUID == "" && len(cleanDel) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "需要指定保留或删除的片段 UUID"})
		return
	}

	affectedSessions := make(map[uint]bool)
	var deletedCount int64
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if req.KeepUUID != "" {
			var kept model.Segment
			if err := tx.Where("uuid = ?", req.KeepUUID).First(&kept).Error; err != nil {
				return fmt.Errorf("保留的片段不存在")
			}
			affectedSessions[kept.SessionID] = true
			if req.LockKept && !kept.Locked {
				if err := tx.Model(&kept).Update("locked", true).Error; err != nil {
					return err
				}
			}
		}
		if len(cleanDel) > 0 {
			var delSegs []model.Segment
			tx.Where("uuid IN ?", cleanDel).Find(&delSegs)
			for _, sg := range delSegs {
				affectedSessions[sg.SessionID] = true
			}
			res := tx.Where("uuid IN ?", cleanDel).Delete(&model.Segment{})
			if res.Error != nil {
				return res.Error
			}
			deletedCount = res.RowsAffected
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	for sid := range affectedSessions {
		s.consensus.InvalidateSession(sid)
		s.syncManualCoveredDraftsForSession(sid)
	}
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "resolve_conflict", "segment", req.KeepUUID, fmt.Sprintf("lock=%v soft_deleted=%d", req.LockKept, deletedCount))
	c.JSON(http.StatusOK, gin.H{
		"ok":            true,
		"keep_uuid":     req.KeepUUID,
		"deleted_count": deletedCount,
	})
}

// ======================= P0-③: 软删除回收站 & P1-④: 片段批量操作 =======================

// GET /api/v1/admin/segments/trash
func (s *Server) handleAdminListTrashSegments(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var segs []model.Segment
	if err := s.db.Unscoped().Preload("Game.Parent").
		Where("deleted_at IS NOT NULL").
		Order("deleted_at DESC").
		Limit(limit).
		Find(&segs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	sessIDs := make([]uint, 0, len(segs))
	userIDs := make([]string, 0, len(segs))
	for _, sg := range segs {
		sessIDs = append(sessIDs, sg.SessionID)
		userIDs = append(userIDs, sg.SubmitterID)
	}
	sessMap := make(map[uint]model.StreamSession)
	if len(sessIDs) > 0 {
		var sessions []model.StreamSession
		s.db.Where("id IN ?", sessIDs).Find(&sessions)
		for _, ss := range sessions {
			sessMap[ss.ID] = ss
		}
	}
	contribMap := make(map[string]model.Contributor)
	if len(userIDs) > 0 {
		var contribs []model.Contributor
		s.db.Where("user_id IN ?", userIDs).Find(&contribs)
		for _, ct := range contribs {
			contribMap[ct.UserID] = ct
		}
	}

	type trashRow struct {
		model.Segment
		SessionDate       string `json:"session_date"`
		SessionTitle      string `json:"session_title"`
		SubmitterNickname string `json:"submitter_nickname"`
		DeletedAtISO      string `json:"deleted_at_iso"`
	}
	rows := make([]trashRow, 0, len(segs))
	for _, sg := range segs {
		ss := sessMap[sg.SessionID]
		ct := contribMap[sg.SubmitterID]
		delAt := ""
		if sg.DeletedAt.Valid {
			delAt = sg.DeletedAt.Time.Format(time.RFC3339)
		}
		rows = append(rows, trashRow{
			Segment:           sg,
			SessionDate:       ss.StreamDate,
			SessionTitle:      ss.Title,
			SubmitterNickname: ct.Nickname,
			DeletedAtISO:      delAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": rows, "total": len(rows)})
}

// POST /api/v1/admin/segments/:uuid/restore
func (s *Server) handleAdminRestoreSegment(c *gin.Context) {
	segUUID := strings.TrimSpace(c.Param("uuid"))
	var seg model.Segment
	if err := s.db.Unscoped().Where("uuid = ? AND deleted_at IS NOT NULL", segUUID).First(&seg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "回收站中未找到该片段"})
		return
	}
	if err := s.db.Unscoped().Model(&model.Segment{}).Where("uuid = ?", seg.UUID).Update("deleted_at", nil).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.consensus.InvalidateSession(seg.SessionID)
	s.syncManualCoveredDraftsForSession(seg.SessionID)
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "restore_segment", "segment", seg.UUID, seg.BVID)
	c.JSON(http.StatusOK, gin.H{"ok": true, "uuid": seg.UUID})
}

// DELETE /api/v1/admin/segments/trash/purge?older_than_days=0
func (s *Server) handleAdminPurgeTrash(c *gin.Context) {
	days, _ := strconv.Atoi(c.DefaultQuery("older_than_days", "0"))
	tx := s.db.Unscoped().Model(&model.Segment{}).Where("deleted_at IS NOT NULL")
	if days > 0 {
		cutoff := time.Now().AddDate(0, 0, -days)
		tx = tx.Where("deleted_at < ?", cutoff)
	}
	var uuids []string
	tx.Pluck("uuid", &uuids)
	if len(uuids) == 0 {
		c.JSON(http.StatusOK, gin.H{"ok": true, "purged": 0})
		return
	}
	err := s.db.Transaction(func(dtx *gorm.DB) error {
		if err := dtx.Where("segment_uuid IN ?", uuids).Delete(&model.SegmentVote{}).Error; err != nil {
			return err
		}
		return dtx.Unscoped().Where("uuid IN ?", uuids).Delete(&model.Segment{}).Error
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "purge_trash", "segment", "batch", fmt.Sprintf("purged=%d older_than_days=%d", len(uuids), days))
	c.JSON(http.StatusOK, gin.H{"ok": true, "purged": len(uuids)})
}

// POST /api/v1/admin/segments/batch
func (s *Server) handleAdminBatchSegments(c *gin.Context) {
	var req struct {
		UUIDs  []string `json:"uuids" binding:"required"`
		Action string   `json:"action" binding:"required"` // lock | unlock | shadow_hide | shadow_show | delete | set_game
		GameID uint     `json:"game_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.UUIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择至少一条片段并指定操作"})
		return
	}
	if len(req.UUIDs) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "单次批量操作最多 200 条"})
		return
	}
	if req.Action == "set_game" {
		var g model.Game
		if err := s.db.First(&g, req.GameID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "目标游戏不存在"})
			return
		}
	}

	var segs []model.Segment
	s.db.Where("uuid IN ?", req.UUIDs).Find(&segs)
	if len(segs) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到匹配的片段"})
		return
	}

	affectedSessions := make(map[uint]bool)
	for _, sg := range segs {
		affectedSessions[sg.SessionID] = true
	}

	var affected int64
	err := s.db.Transaction(func(tx *gorm.DB) error {
		switch req.Action {
		case "lock":
			res := tx.Model(&model.Segment{}).Where("uuid IN ?", req.UUIDs).Update("locked", true)
			affected = res.RowsAffected
			return res.Error
		case "unlock":
			res := tx.Model(&model.Segment{}).Where("uuid IN ?", req.UUIDs).Update("locked", false)
			affected = res.RowsAffected
			return res.Error
		case "shadow_hide":
			res := tx.Model(&model.Segment{}).Where("uuid IN ?", req.UUIDs).Update("shadow_hidden", true)
			affected = res.RowsAffected
			return res.Error
		case "shadow_show":
			res := tx.Model(&model.Segment{}).Where("uuid IN ?", req.UUIDs).Update("shadow_hidden", false)
			affected = res.RowsAffected
			return res.Error
		case "delete":
			res := tx.Where("uuid IN ?", req.UUIDs).Delete(&model.Segment{})
			affected = res.RowsAffected
			return res.Error
		case "set_game":
			res := tx.Model(&model.Segment{}).Where("uuid IN ?", req.UUIDs).Update("game_id", req.GameID)
			affected = res.RowsAffected
			return res.Error
		default:
			return fmt.Errorf("不支持的批量操作: %s", req.Action)
		}
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	for sid := range affectedSessions {
		s.consensus.InvalidateSession(sid)
		s.syncManualCoveredDraftsForSession(sid)
	}
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "batch_segments", "segment", req.Action, fmt.Sprintf("affected=%d game_id=%d", affected, req.GameID))
	c.JSON(http.StatusOK, gin.H{"ok": true, "affected": affected})
}

// ======================= P0-②: 众包认领审核撤回 & 视觉草稿管理 =======================

// GET /api/v1/admin/claims?status=active|reverted|all&limit=100
func (s *Server) handleAdminListClaims(c *gin.Context) {
	status := strings.TrimSpace(c.DefaultQuery("status", "active"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 300 {
		limit = 100
	}

	tx := s.db.Model(&model.UnconfirmedClaimLog{})
	if status == "active" || status == "reverted" {
		tx = tx.Where("status = ?", status)
	}
	var logs []model.UnconfirmedClaimLog
	if err := tx.Order("created_at DESC").Limit(limit).Find(&logs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	sessIDs := make([]uint, 0, len(logs))
	userIDs := make([]string, 0, len(logs))
	for _, lg := range logs {
		sessIDs = append(sessIDs, lg.SessionID)
		userIDs = append(userIDs, lg.SubmitterID)
	}
	sessMap := make(map[uint]model.StreamSession)
	if len(sessIDs) > 0 {
		var sessions []model.StreamSession
		s.db.Preload("Videos").Where("id IN ?", sessIDs).Find(&sessions)
		for _, ss := range sessions {
			sessMap[ss.ID] = ss
		}
	}
	contribMap := make(map[string]model.Contributor)
	if len(userIDs) > 0 {
		var contribs []model.Contributor
		s.db.Where("user_id IN ?", userIDs).Find(&contribs)
		for _, ct := range contribs {
			contribMap[ct.UserID] = ct
		}
	}

	thumbDir := s.unconfirmedThumbsDir()
	type claimRow struct {
		model.UnconfirmedClaimLog
		SessionDate        string `json:"session_date"`
		SessionTitle       string `json:"session_title"`
		PrimaryBVID        string `json:"primary_bvid"`
		ThumbURL           string `json:"thumb_url,omitempty"`
		SubmitterTrust     int    `json:"submitter_trust_level"`
		SubmitterShadowban bool   `json:"submitter_shadowbanned"`
	}
	rows := make([]claimRow, 0, len(logs))
	for _, lg := range logs {
		ss := sessMap[lg.SessionID]
		ct := contribMap[lg.SubmitterID]
		primaryBV := ""
		for _, v := range ss.Videos {
			if primaryBV == "" || v.SourceType == model.SourceOfficial {
				primaryBV = v.BVID
				if v.SourceType == model.SourceOfficial {
					break
				}
			}
		}
		thumbURL := ""
		safeID := sanitizeDraftIDForFile(lg.DraftID)
		thumbName := strconv.FormatUint(uint64(lg.SessionID), 10) + "_" + safeID + ".jpg"
		if safeThumbFilenameRe.MatchString(thumbName) {
			if info, err := os.Stat(filepath.Join(thumbDir, thumbName)); err == nil && !info.IsDir() {
				thumbURL = "/api/v1/unconfirmed-thumbs/" + thumbName
			}
		}
		rows = append(rows, claimRow{
			UnconfirmedClaimLog: lg,
			SessionDate:         ss.StreamDate,
			SessionTitle:        ss.Title,
			PrimaryBVID:         primaryBV,
			ThumbURL:            thumbURL,
			SubmitterTrust:      ct.TrustLevel,
			SubmitterShadowban:  ct.Shadowbanned,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": rows, "total": len(rows)})
}

// POST /api/v1/admin/claims/:id/revert — 撤回错误众包认领，将草稿打回「未知游戏（待确认）」并软删同步入库片段
func (s *Server) handleAdminRevertClaim(c *gin.Context) {
	id64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的认领记录 ID"})
		return
	}
	var req struct {
		ShadowbanUser bool `json:"shadowban_user"`
	}
	_ = c.ShouldBindJSON(&req)

	var claim model.UnconfirmedClaimLog
	if err := s.db.First(&claim, uint(id64)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "认领记录不存在"})
		return
	}
	if claim.Status == "reverted" {
		c.JSON(http.StatusOK, gin.H{"ok": true, "already_reverted": true})
		return
	}

	err = s.db.Transaction(func(tx *gorm.DB) error {
		// 1. 恢复 AIAnalysisJob 中对应草稿
		var job model.AIAnalysisJob
		if err := tx.Where("session_id = ? AND status = ?", claim.SessionID, "done").Order("id DESC").First(&job).Error; err == nil {
			var drafts []model.AIDraftSegment
			if json.Unmarshal([]byte(job.DraftsJSON), &drafts) == nil {
				for i := range drafts {
					if drafts[i].ID == claim.DraftID {
						label := strings.TrimSpace(claim.PrevLabel)
						if label == "" || !strings.HasPrefix(label, "未知游戏") {
							label = "未知游戏（待确认）"
						}
						drafts[i].MatchedGameID = nil
						drafts[i].MatchSource = ""
						drafts[i].GameName = label
						drafts[i].SuggestedName = label
						drafts[i].SuggestedNameEN = ""
						drafts[i].SuggestedHeaderImg = ""
						drafts[i].SuggestedSteamAppID = nil
						drafts[i].SuggestedBangumiID = nil
						drafts[i].Status = "pending"
						drafts[i].AdoptedSegmentUUID = ""
						drafts[i].Evidence = "管理员已撤回错误众包认领，等待重新识别"
						break
					}
				}
				if raw, mErr := json.Marshal(drafts); mErr == nil {
					_ = tx.Model(&job).Update("drafts_json", string(raw)).Error
				}
			}
		}

		// 2. 若认领时同步落库了正式 Segment，软删之
		if claim.AdoptedSegmentUUID != "" {
			_ = tx.Where("uuid = ?", claim.AdoptedSegmentUUID).Delete(&model.Segment{}).Error
		}

		// 3. 标记认领流水已撤回
		now := time.Now()
		claim.Status = "reverted"
		claim.RevertedAt = &now
		if err := tx.Save(&claim).Error; err != nil {
			return err
		}

		// 4. 可选顺手 Shadowban 乱认账号
		if req.ShadowbanUser && claim.SubmitterID != "" {
			_ = tx.Model(&model.Contributor{}).Where("user_id = ?", claim.SubmitterID).Updates(map[string]any{
				"shadowbanned": true,
				"trust_level":  model.TrustNewbie,
			}).Error
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.consensus.InvalidateSession(claim.SessionID)
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "revert_claim", "claim", strconv.FormatUint(id64, 10), fmt.Sprintf("session=%d draft=%s shadowban=%v", claim.SessionID, claim.DraftID, req.ShadowbanUser))
	c.JSON(http.StatusOK, gin.H{"ok": true, "claim": claim})
}

// GET /api/v1/admin/ai-jobs?only_unconfirmed=false&q=
func (s *Server) handleAdminListAIJobs(c *gin.Context) {
	onlyUnconfirmed := c.Query("only_unconfirmed") == "true"
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 400 {
		limit = 100
	}

	var jobs []model.AIAnalysisJob
	s.db.Where("status = ?", "done").Order("id DESC").Find(&jobs)

	var sessions []model.StreamSession
	s.db.Preload("Videos").Find(&sessions)
	sessMap := make(map[uint]model.StreamSession, len(sessions))
	for _, ss := range sessions {
		sessMap[ss.ID] = ss
	}

	type aiJobSummary struct {
		JobID            uint   `json:"job_id"`
		SessionID        uint   `json:"session_id"`
		StreamDate       string `json:"stream_date"`
		SessionTitle     string `json:"session_title"`
		PrimaryBVID      string `json:"primary_bvid"`
		Model            string `json:"model"`
		TotalDrafts      int    `json:"total_drafts"`
		ConfirmedDrafts  int    `json:"confirmed_drafts"`
		UnconfirmedCount int    `json:"unconfirmed_count"`
		DismissedCount   int    `json:"dismissed_count"`
		UpdatedAt        string `json:"updated_at"`
	}

	seen := make(map[uint]bool)
	rows := make([]aiJobSummary, 0)
	for _, j := range jobs {
		if seen[j.SessionID] {
			continue
		}
		seen[j.SessionID] = true
		ss, ok := sessMap[j.SessionID]
		if !ok {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(ss.Title), q) && !strings.Contains(strings.ToLower(ss.StreamDate), q) && !strings.Contains(strings.ToLower(j.BVID), q) {
			continue
		}
		var drafts []model.AIDraftSegment
		_ = json.Unmarshal([]byte(j.DraftsJSON), &drafts)
		confirmed, unconf, dismissed := 0, 0, 0
		for _, d := range drafts {
			if d.Status == "dismissed" {
				dismissed++
			} else if isUnconfirmedAIDraft(d) {
				unconf++
			} else if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
				confirmed++
			}
		}
		if onlyUnconfirmed && unconf == 0 {
			continue
		}
		primaryBV := j.BVID
		if primaryBV == "" && len(ss.Videos) > 0 {
			primaryBV = ss.Videos[0].BVID
		}
		rows = append(rows, aiJobSummary{
			JobID:            j.ID,
			SessionID:        j.SessionID,
			StreamDate:       ss.StreamDate,
			SessionTitle:     ss.Title,
			PrimaryBVID:      primaryBV,
			Model:            j.Model,
			TotalDrafts:      len(drafts),
			ConfirmedDrafts:  confirmed,
			UnconfirmedCount: unconf,
			DismissedCount:   dismissed,
			UpdatedAt:        j.UpdatedAt.Format(time.RFC3339),
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].UnconfirmedCount != rows[j].UnconfirmedCount {
			return rows[i].UnconfirmedCount > rows[j].UnconfirmedCount
		}
		return rows[i].StreamDate > rows[j].StreamDate
	})
	if len(rows) > limit {
		rows = rows[:limit]
	}
	c.JSON(http.StatusOK, gin.H{"items": rows, "total": len(rows)})
}

// POST /api/v1/admin/ai-jobs/:sessionId/drafts/:draftId/dismiss — 后台将明显非游戏/黑屏/待机的待认项直接跳过
func (s *Server) handleAdminDismissUnconfirmedDraft(c *gin.Context) {
	sid64, err := strconv.ParseUint(c.Param("sessionId"), 10, 64)
	if err != nil || sid64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 sessionId"})
		return
	}
	draftID := strings.TrimSpace(c.Param("draftId"))
	var job model.AIAnalysisJob
	if err := s.db.Where("session_id = ? AND status = ?", uint(sid64), "done").Order("id DESC").First(&job).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到该场次的视觉草稿"})
		return
	}
	var drafts []model.AIDraftSegment
	if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "解析草稿失败"})
		return
	}
	found := false
	for i := range drafts {
		if drafts[i].ID == draftID {
			drafts[i].Status = "dismissed"
			drafts[i].Evidence = "管理员在后台标记为非游戏/跳过"
			found = true
			break
		}
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到指定草稿"})
		return
	}
	raw, _ := json.Marshal(drafts)
	if err := s.db.Model(&job).Update("drafts_json", string(raw)).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "dismiss_unconfirmed_draft", "ai_draft", fmt.Sprintf("%d:%s", sid64, draftID), "admin dismissed")
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// DELETE /api/v1/admin/ai-jobs/:sessionId — 删除某场次全部 AI 视觉草稿（便于重跑或清理错误自动分段）
func (s *Server) handleAdminDeleteSessionAIJobs(c *gin.Context) {
	sid64, err := strconv.ParseUint(c.Param("sessionId"), 10, 64)
	if err != nil || sid64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 sessionId"})
		return
	}
	res := s.db.Where("session_id = ?", uint(sid64)).Delete(&model.AIAnalysisJob{})
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": res.Error.Error()})
		return
	}
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "delete_ai_jobs", "session", strconv.FormatUint(sid64, 10), fmt.Sprintf("deleted_jobs=%d", res.RowsAffected))
	c.JSON(http.StatusOK, gin.H{"ok": true, "deleted": res.RowsAffected})
}

// ======================= P1-⑤: 重复游戏自动检测 =======================

func normalizeGameKey(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// 重复游戏检测已升级并统一迁移至 handler_admin_games.go

// ======================= P2-⑦: 异常数据体检 & 场次拆分/视频删/清孤儿 =======================

// GET /api/v1/admin/health-check
func (s *Server) handleAdminHealthCheck(c *gin.Context) {
	var sessions []model.StreamSession
	s.db.Preload("Videos").Order("stream_date DESC, id DESC").Find(&sessions)

	type emptySessionItem struct {
		ID         uint   `json:"id"`
		StreamDate string `json:"stream_date"`
		Title      string `json:"title"`
	}
	type sameDayGroup struct {
		StreamDate string   `json:"stream_date"`
		Count      int      `json:"count"`
		SessionIDs []uint   `json:"session_ids"`
		Titles     []string `json:"titles"`
	}
	type unalignedVideoItem struct {
		SessionID   uint   `json:"session_id"`
		StreamDate  string `json:"stream_date"`
		BVID        string `json:"bvid"`
		Title       string `json:"title"`
		Duration    int    `json:"duration"`
		OfficialDur int    `json:"official_duration"`
	}

	emptySessions := make([]emptySessionItem, 0)
	byDate := make(map[string][]model.StreamSession)
	unalignedVideos := make([]unalignedVideoItem, 0)
	sessMaxDur := make(map[uint]int, len(sessions))

	for _, ss := range sessions {
		byDate[ss.StreamDate] = append(byDate[ss.StreamDate], ss)
		if len(ss.Videos) == 0 {
			emptySessions = append(emptySessions, emptySessionItem{
				ID: ss.ID, StreamDate: ss.StreamDate, Title: ss.Title,
			})
			continue
		}
		maxDur := 0
		officialDur := 0
		for _, v := range ss.Videos {
			if v.Duration > maxDur {
				maxDur = v.Duration
			}
			if v.SourceType == model.SourceOfficial && v.Duration > officialDur {
				officialDur = v.Duration
			}
		}
		sessMaxDur[ss.ID] = maxDur
		if officialDur > 0 {
			for _, v := range ss.Videos {
				if v.SourceType == model.SourceThirdParty && math.Abs(v.OffsetSec) < 0.5 && math.Abs(float64(v.Duration-officialDur)) > 300 {
					unalignedVideos = append(unalignedVideos, unalignedVideoItem{
						SessionID:   ss.ID,
						StreamDate:  ss.StreamDate,
						BVID:        v.BVID,
						Title:       v.Title,
						Duration:    v.Duration,
						OfficialDur: officialDur,
					})
				}
			}
		}
	}

	sameDayMulti := make([]sameDayGroup, 0)
	for date, list := range byDate {
		if len(list) > 1 {
			ids := make([]uint, 0, len(list))
			titles := make([]string, 0, len(list))
			for _, ss := range list {
				ids = append(ids, ss.ID)
				titles = append(titles, ss.Title)
			}
			sameDayMulti = append(sameDayMulti, sameDayGroup{
				StreamDate: date,
				Count:      len(list),
				SessionIDs: ids,
				Titles:     titles,
			})
		}
	}
	sort.Slice(sameDayMulti, func(i, j int) bool { return sameDayMulti[i].StreamDate > sameDayMulti[j].StreamDate })

	// 异常时长片段
	var segs []model.Segment
	s.db.Preload("Game").Where("shadow_hidden = ?", false).Find(&segs)
	type abnormalSeg struct {
		UUID      string  `json:"uuid"`
		SessionID uint    `json:"session_id"`
		BVID      string  `json:"bvid"`
		GameName  string  `json:"game_name"`
		StartTime float64 `json:"start_time"`
		EndTime   float64 `json:"end_time"`
		Duration  float64 `json:"duration"`
		Issue     string  `json:"issue"`
	}
	abnormalSegs := make([]abnormalSeg, 0)
	for _, sg := range segs {
		dur := sg.EndTime - sg.StartTime
		issue := ""
		if dur < 30 {
			issue = "过短 (<30s)"
		} else if dur > 43200 {
			issue = "过长 (>12h)"
		} else if maxD := sessMaxDur[sg.SessionID]; maxD > 0 && sg.EndTime > float64(maxD)+600 {
			issue = fmt.Sprintf("超出视频总长 (%ds)", maxD)
		}
		if issue != "" {
			gName := fmt.Sprintf("#%d", sg.GameID)
			if sg.Game != nil {
				gName = sg.Game.Name
			}
			abnormalSegs = append(abnormalSegs, abnormalSeg{
				UUID: sg.UUID, SessionID: sg.SessionID, BVID: sg.BVID, GameName: gName,
				StartTime: sg.StartTime, EndTime: sg.EndTime, Duration: math.Round(dur), Issue: issue,
			})
		}
	}

	// 缺封面/0切片僵尸游戏
	var games []model.Game
	s.db.Where("type != ?", model.GameTypeCategory).Find(&games)
	type cntRow struct {
		GameID uint
		Cnt    int64
	}
	var cnts []cntRow
	s.db.Model(&model.Segment{}).Select("game_id, count(*) as cnt").Where("shadow_hidden = ?", false).Group("game_id").Scan(&cnts)
	cntMap := make(map[uint]int64, len(cnts))
	for _, r := range cnts {
		cntMap[r.GameID] = r.Cnt
	}
	noCoverGames := make([]model.Game, 0)
	zeroSegGames := 0
	for _, g := range games {
		if strings.TrimSpace(g.HeaderImage) == "" {
			noCoverGames = append(noCoverGames, g)
		}
		if cntMap[g.ID] == 0 {
			zeroSegGames++
		}
	}
	if len(noCoverGames) > 50 {
		noCoverGames = noCoverGames[:50]
	}

	conflicts, _ := s.detectOverlapConflicts()

	c.JSON(http.StatusOK, gin.H{
		"checked_at":        time.Now().Format(time.RFC3339),
		"overlap_conflicts": len(conflicts),
		"abnormal_segments": abnormalSegs,
		"empty_sessions":    emptySessions,
		"same_day_multi":    sameDayMulti,
		"unaligned_videos":  unalignedVideos,
		"no_cover_games":    noCoverGames,
		"zero_seg_games":    zeroSegGames,
	})
}

// POST /api/v1/admin/sessions/cleanup-empty — 清理无视频且无有效切片的孤儿场次
func (s *Server) handleAdminCleanupEmptySessions(c *gin.Context) {
	var sessions []model.StreamSession
	s.db.Preload("Videos").Find(&sessions)
	deleted := 0
	for _, ss := range sessions {
		if len(ss.Videos) > 0 {
			continue
		}
		var segCnt int64
		s.db.Model(&model.Segment{}).Where("session_id = ?", ss.ID).Count(&segCnt)
		if segCnt > 0 {
			continue
		}
		if err := s.db.Delete(&ss).Error; err == nil {
			deleted++
		}
	}
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "cleanup_empty_sessions", "session", "batch", fmt.Sprintf("deleted=%d", deleted))
	c.JSON(http.StatusOK, gin.H{"ok": true, "deleted": deleted})
}

// POST /api/v1/admin/sessions/split — 将某个 BV 从当前场次拆分为独立新场次
func (s *Server) handleAdminSplitVideoToNewSession(c *gin.Context) {
	var req struct {
		BVID string `json:"bvid" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "需要提供 bvid"})
		return
	}
	var video model.Video
	if err := s.db.Where("bvid = ?", strings.TrimSpace(req.BVID)).First(&video).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "视频不存在"})
		return
	}
	var siblingCnt int64
	s.db.Model(&model.Video{}).Where("session_id = ?", video.SessionID).Count(&siblingCnt)
	if siblingCnt <= 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该场次仅有这一个视频，无需拆分"})
		return
	}

	oldSessID := video.SessionID
	newSess := model.StreamSession{
		StreamDate: video.StreamDate,
		Title:      video.Title,
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&newSess).Error; err != nil {
			return err
		}
		return tx.Model(&video).Updates(map[string]any{
			"session_id": newSess.ID,
			"offset_sec": 0,
		}).Error
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.consensus.InvalidateSession(oldSessID)
	s.consensus.InvalidateSession(newSess.ID)
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "split_session", "video", video.BVID, fmt.Sprintf("old_session=%d new_session=%d", oldSessID, newSess.ID))
	c.JSON(http.StatusOK, gin.H{"ok": true, "new_session": newSess})
}

// DELETE /api/v1/admin/videos/:bvid — 删除误收录的视频源（若该场次再无视频且无切片则一并清理）
func (s *Server) handleAdminDeleteVideo(c *gin.Context) {
	bvid := strings.TrimSpace(c.Param("bvid"))
	var video model.Video
	if err := s.db.Where("bvid = ?", bvid).First(&video).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "视频不存在"})
		return
	}
	oldSessID := video.SessionID
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("video_id = ?", video.ID).Delete(&model.VideoPart{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&video).Error; err != nil {
			return err
		}
		var remVideos, remSegs int64
		tx.Model(&model.Video{}).Where("session_id = ?", oldSessID).Count(&remVideos)
		tx.Model(&model.Segment{}).Where("session_id = ?", oldSessID).Count(&remSegs)
		if remVideos == 0 && remSegs == 0 {
			_ = tx.Delete(&model.StreamSession{}, oldSessID).Error
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.consensus.InvalidateSession(oldSessID)
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "delete_video", "video", bvid, fmt.Sprintf("session=%d title=%s", oldSessID, video.Title))
	c.JSON(http.StatusOK, gin.H{"ok": true, "bvid": bvid})
}

// ======================= P2-⑧: 同 IP Hash 关联排查与异常行为雷达 =======================

// GET /api/v1/admin/ip-clusters
func (s *Server) handleAdminIPClusters(c *gin.Context) {
	var contribs []model.Contributor
	s.db.Order("updated_at DESC").Find(&contribs)

	// 统计每个用户提交切片的踩票率
	type segStat struct {
		SubmitterID string
		SegCnt      int64
		DownCnt     int64
		NegScoreCnt int64
	}
	var segStats []segStat
	s.db.Model(&model.Segment{}).
		Select("submitter_id, count(*) as seg_cnt, sum(downvotes) as down_cnt, sum(case when score <= 0 then 1 else 0 end) as neg_score_cnt").
		Group("submitter_id").
		Scan(&segStats)
	statMap := make(map[string]segStat, len(segStats))
	for _, st := range segStats {
		statMap[st.SubmitterID] = st
	}

	// 按 last_ip_hash 聚合同网络多号集群
	byIP := make(map[string][]model.Contributor)
	type radarUser struct {
		model.Contributor
		LiveSegments int64  `json:"live_segments"`
		TotalDown    int64  `json:"total_downvotes"`
		NegSegments  int64  `json:"neg_segments"`
		RiskReason   string `json:"risk_reason"`
	}
	radar := make([]radarUser, 0)

	for _, ct := range contribs {
		if ct.LastIPHash != "" {
			byIP[ct.LastIPHash] = append(byIP[ct.LastIPHash], ct)
		}
		st := statMap[ct.UserID]
		reasons := make([]string, 0)
		if ct.Shadowbanned {
			reasons = append(reasons, "已影封")
		}
		if st.NegScoreCnt >= 2 {
			reasons = append(reasons, fmt.Sprintf("%d 条负分片段", st.NegScoreCnt))
		}
		if st.DownCnt >= 3 {
			reasons = append(reasons, fmt.Sprintf("累计被踩 %d 次", st.DownCnt))
		}
		if ct.TrustLevel == model.TrustNewbie && st.SegCnt >= 10 {
			reasons = append(reasons, fmt.Sprintf("Lv.0 高频提交 %d 条", st.SegCnt))
		}
		if len(reasons) > 0 {
			radar = append(radar, radarUser{
				Contributor:  ct,
				LiveSegments: st.SegCnt,
				TotalDown:    st.DownCnt,
				NegSegments:  st.NegScoreCnt,
				RiskReason:   strings.Join(reasons, " · "),
			})
		}
	}

	type ipCluster struct {
		IPHash          string              `json:"ip_hash"`
		AccountCount    int                 `json:"account_count"`
		ShadowbanCount  int                 `json:"shadowban_count"`
		TotalSegments   int                 `json:"total_segments"`
		Accounts        []model.Contributor `json:"accounts"`
	}
	clusters := make([]ipCluster, 0)
	for iph, list := range byIP {
		if len(list) < 2 {
			continue
		}
		sbCnt, totalSegs := 0, 0
		for _, ct := range list {
			if ct.Shadowbanned {
				sbCnt++
			}
			totalSegs += ct.TotalSegments
		}
		clusters = append(clusters, ipCluster{
			IPHash:         iph,
			AccountCount:   len(list),
			ShadowbanCount: sbCnt,
			TotalSegments:  totalSegs,
			Accounts:       list,
		})
	}
	sort.Slice(clusters, func(i, j int) bool {
		if clusters[i].AccountCount != clusters[j].AccountCount {
			return clusters[i].AccountCount > clusters[j].AccountCount
		}
		return clusters[i].TotalSegments > clusters[j].TotalSegments
	})
	sort.Slice(radar, func(i, j int) bool {
		return radar[i].TotalDown > radar[j].TotalDown
	})

	c.JSON(http.StatusOK, gin.H{
		"clusters": clusters,
		"radar":    radar,
	})
}

// POST /api/v1/admin/ip-clusters/:ipHash/shadowban — 按 IP Hash 批量影封/解封关联的所有马甲账号（跳过 Lv.2+ 认证协作者）
func (s *Server) handleAdminShadowbanIPCluster(c *gin.Context) {
	ipHash := strings.TrimSpace(c.Param("ipHash"))
	if len(ipHash) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 ip_hash"})
		return
	}
	var req struct {
		Shadowbanned bool `json:"shadowbanned"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res := s.db.Model(&model.Contributor{}).
		Where("last_ip_hash = ? AND trust_level < ?", ipHash, model.TrustTrusted).
		Update("shadowbanned", req.Shadowbanned)
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": res.Error.Error()})
		return
	}
	s.writeAuditLog(c, "shadowban_ip_cluster", "ip_hash", ipHash, fmt.Sprintf("shadowbanned=%v affected=%d", req.Shadowbanned, res.RowsAffected))
	c.JSON(http.StatusOK, gin.H{"ok": true, "affected": res.RowsAffected})
}

// ======================= P2-⑨: SQLite 热备份、系统状态与孤儿截图清理 =======================

func (s *Server) computeThumbStats() (totalFiles int, totalBytes int64, orphanFiles []string, orphanBytes int64) {
	dir := s.unconfirmedThumbsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0, nil, 0
	}
	activeDrafts, _, _ := s.collectActiveUnconfirmedDrafts()
	activeNames := make(map[string]bool, len(activeDrafts))
	for _, d := range activeDrafts {
		name := strconv.FormatUint(uint64(d.sid), 10) + "_" + sanitizeDraftIDForFile(d.draft.ID) + ".jpg"
		activeNames[name] = true
	}
	// 同时保留仍在近 30 天认领审核流水里的预览图，避免后台审核时缩略图裂开
	var recentClaims []model.UnconfirmedClaimLog
	s.db.Where("created_at > ?", time.Now().AddDate(0, 0, -30)).Find(&recentClaims)
	for _, cl := range recentClaims {
		name := strconv.FormatUint(uint64(cl.SessionID), 10) + "_" + sanitizeDraftIDForFile(cl.DraftID) + ".jpg"
		activeNames[name] = true
	}

	for _, e := range entries {
		if e.IsDir() || !safeThumbFilenameRe.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		totalFiles++
		totalBytes += info.Size()
		if !activeNames[e.Name()] {
			orphanFiles = append(orphanFiles, e.Name())
			orphanBytes += info.Size()
		}
	}
	return
}

// GET /api/v1/admin/system/status
func (s *Server) handleAdminSystemStatus(c *gin.Context) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	var dbSize, walSize int64
	if st, err := os.Stat(s.cfg.SQLitePath); err == nil {
		dbSize = st.Size()
	}
	if st, err := os.Stat(s.cfg.SQLitePath + "-wal"); err == nil {
		walSize = st.Size()
	}

	totalThumbs, totalThumbBytes, orphans, orphanBytes := s.computeThumbStats()

	c.JSON(http.StatusOK, gin.H{
		"pure_data_mode":       s.cfg.PureDataMode,
		"started_at":           s.startedAt.Format(time.RFC3339),
		"uptime_sec":           int64(time.Since(s.startedAt).Seconds()),
		"go_version":           runtime.Version(),
		"goroutines":           runtime.NumGoroutine(),
		"heap_alloc_bytes":     mem.HeapAlloc,
		"sqlite_path":          filepath.Base(s.cfg.SQLitePath),
		"sqlite_size_bytes":    dbSize,
		"sqlite_wal_bytes":     walSize,
		"thumbs_total_files":   totalThumbs,
		"thumbs_total_bytes":   totalThumbBytes,
		"thumbs_orphan_files":  len(orphans),
		"thumbs_orphan_bytes":  orphanBytes,
		"server_time":          time.Now().Format(time.RFC3339),
	})
}

// GET /api/v1/admin/backup/sqlite — 使用 SQLite VACUUM INTO 一致性热备份并流式下载 .db 文件
func (s *Server) handleAdminBackupSQLite(c *gin.Context) {
	if s.cfg.DatabaseURL != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "当前使用外部 PostgreSQL 数据库，请使用 JSON 快照或 pg_dump 备份"})
		return
	}
	tmpFile, err := os.CreateTemp("", "biliup-backup-*.db")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建临时备份文件失败"})
		return
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Remove(tmpPath)
	defer os.Remove(tmpPath)

	escaped := strings.ReplaceAll(tmpPath, "'", "''")
	if err := s.db.Exec("VACUUM INTO '" + escaped + "'").Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "SQLite 热备份失败: " + err.Error()})
		return
	}
	filename := fmt.Sprintf("biliup-clip-db-%s.db", time.Now().Format("20060102-150405"))
	s.writeAuditLog(c, "backup_sqlite", "system", filename, "VACUUM INTO hot backup")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Header("Content-Type", "application/x-sqlite3")
	c.File(tmpPath)
}

// POST /api/v1/admin/system/cleanup-thumbs — 清理已失效/已认领完的孤儿待确认缩略图
func (s *Server) handleAdminCleanupOrphanThumbs(c *gin.Context) {
	_, _, orphans, _ := s.computeThumbStats()
	dir := s.unconfirmedThumbsDir()
	removed := 0
	var freedBytes int64
	for _, name := range orphans {
		full := filepath.Join(dir, name)
		if info, err := os.Stat(full); err == nil {
			if os.Remove(full) == nil {
				removed++
				freedBytes += info.Size()
			}
		}
	}
	s.writeAuditLog(c, "cleanup_orphan_thumbs", "system", "thumbs", fmt.Sprintf("removed=%d freed_bytes=%d", removed, freedBytes))
	c.JSON(http.StatusOK, gin.H{
		"ok":          true,
		"removed":     removed,
		"freed_bytes": freedBytes,
	})
}

// ======================= P2-⑩: 运营趋势 & 按月回放覆盖率 =======================

// GET /api/v1/admin/analytics
func (s *Server) handleAdminAnalytics(c *gin.Context) {
	// 1. 近 14 天每日活跃趋势
	days := 14
	now := time.Now()
	startDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -(days - 1))

	type dailyPoint struct {
		Date      string `json:"date"`
		Segments  int    `json:"segments"`
		Claims    int    `json:"claims"`
		Votes     int    `json:"votes"`
		Guestbook int    `json:"guestbook"`
	}
	dayMap := make(map[string]*dailyPoint, days)
	daily := make([]*dailyPoint, 0, days)
	for i := 0; i < days; i++ {
		dStr := startDay.AddDate(0, 0, i).Format("2006-01-02")
		pt := &dailyPoint{Date: dStr}
		dayMap[dStr] = pt
		daily = append(daily, pt)
	}

	var recentSegs []model.Segment
	s.db.Select("created_at").Where("created_at >= ? AND shadow_hidden = ?", startDay, false).Find(&recentSegs)
	for _, x := range recentSegs {
		if pt := dayMap[x.CreatedAt.Format("2006-01-02")]; pt != nil {
			pt.Segments++
		}
	}
	var recentClaims []model.UnconfirmedClaimLog
	s.db.Select("created_at").Where("created_at >= ? AND status = ?", startDay, "active").Find(&recentClaims)
	for _, x := range recentClaims {
		if pt := dayMap[x.CreatedAt.Format("2006-01-02")]; pt != nil {
			pt.Claims++
		}
	}
	var recentVotes []model.SegmentVote
	s.db.Select("created_at").Where("created_at >= ? AND shadow_hidden = ?", startDay, false).Find(&recentVotes)
	for _, x := range recentVotes {
		if pt := dayMap[x.CreatedAt.Format("2006-01-02")]; pt != nil {
			pt.Votes++
		}
	}
	var recentGB []model.GuestbookMessage
	s.db.Select("created_at").Where("created_at >= ? AND hidden = ? AND shadow_hidden = ?", startDay, false, false).Find(&recentGB)
	for _, x := range recentGB {
		if pt := dayMap[x.CreatedAt.Format("2006-01-02")]; pt != nil {
			pt.Guestbook++
		}
	}

	// 2. 按月份统计直播回放覆盖率（人工切片 / 视觉分段 / 未覆盖 / 剩余待认领）
	var sessions []model.StreamSession
	s.db.Select("id, stream_date").Find(&sessions)

	var manualSids []uint
	s.db.Model(&model.Segment{}).Where("shadow_hidden = ? AND score > ?", false, service.HideScoreThreshold).Distinct("session_id").Pluck("session_id", &manualSids)
	manualSet := make(map[uint]bool, len(manualSids))
	for _, id := range manualSids {
		manualSet[id] = true
	}

	var aiSids []uint
	s.db.Model(&model.AIAnalysisJob{}).Where("status = ?", "done").Distinct("session_id").Pluck("session_id", &aiSids)
	aiSet := make(map[uint]bool, len(aiSids))
	for _, id := range aiSids {
		aiSet[id] = true
	}

	activeUnconf, _, _ := s.collectActiveUnconfirmedDrafts()
	unconfBySess := make(map[uint]int)
	for _, d := range activeUnconf {
		unconfBySess[d.sid]++
	}

	type monthCoverage struct {
		Month          string `json:"month"`
		TotalSessions  int    `json:"total_sessions"`
		ManualCovered  int    `json:"manual_covered"`
		AIOnlyCovered  int    `json:"ai_only_covered"`
		Uncovered      int    `json:"uncovered"`
		UnconfirmedCnt int    `json:"unconfirmed_count"`
	}
	mMap := make(map[string]*monthCoverage)
	for _, ss := range sessions {
		m := "未知"
		if len(ss.StreamDate) >= 7 {
			m = ss.StreamDate[:7]
		}
		row := mMap[m]
		if row == nil {
			row = &monthCoverage{Month: m}
			mMap[m] = row
		}
		row.TotalSessions++
		row.UnconfirmedCnt += unconfBySess[ss.ID]
		if manualSet[ss.ID] {
			row.ManualCovered++
		} else if aiSet[ss.ID] {
			row.AIOnlyCovered++
		} else {
			row.Uncovered++
		}
	}
	months := make([]*monthCoverage, 0, len(mMap))
	for _, row := range mMap {
		months = append(months, row)
	}
	sort.Slice(months, func(i, j int) bool { return months[i].Month > months[j].Month })

	c.JSON(http.StatusOK, gin.H{
		"daily":          daily,
		"month_coverage": months,
	})
}
