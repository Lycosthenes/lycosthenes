package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
)

type visionTaskPart struct {
	BVID        string                  `json:"bvid,omitempty"`
	Page        int                     `json:"page"`
	CID         int64                   `json:"cid"`
	Duration    int                     `json:"duration"`
	StartOffset int                     `json:"start_offset"`
	PartTitle   string                  `json:"part_title"`
	Videoshot   *bilibili.VideoshotData `json:"videoshot,omitempty"`
}

type visionTaskItem struct {
	SessionID  uint             `json:"session_id"`
	StreamDate string           `json:"stream_date"`
	Title      string           `json:"title"`
	AllTitles  []string         `json:"all_titles"`
	BVID       string           `json:"bvid"`
	SourceType string           `json:"source_type"`
	Variant    string           `json:"variant"`
	Duration   int              `json:"duration"`
	OffsetSec  float64          `json:"offset_sec"`
	Parts      []visionTaskPart `json:"parts"`
}

// GET /api/v1/admin/vision/tasks?mode=pending|month|sessions&month=YYYY-MM&sessions=1,2&include_tagged=false&limit=50
// 供独立离线 vision-tagger 子项目通过标准 HTTP API 拉取待分析场次及后端统一对齐好的分P时间轴与雪碧图元数据（零 DB 直连）。
func (s *Server) handleAdminVisionTasks(c *gin.Context) {
	mode := strings.ToLower(strings.TrimSpace(c.DefaultQuery("mode", "pending")))
	month := strings.TrimSpace(c.Query("month"))
	sessionsParam := strings.TrimSpace(c.Query("sessions"))
	includeTagged := c.Query("include_tagged") == "true"
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit <= 0 {
		limit = 50
	}
	if limit > 300 {
		limit = 300
	}

	var explicitIDs []uint
	if sessionsParam != "" {
		mode = "sessions"
		includeTagged = true
		for _, part := range strings.Split(sessionsParam, ",") {
			if id64, err := strconv.ParseUint(strings.TrimSpace(part), 10, 64); err == nil && id64 > 0 {
				explicitIDs = append(explicitIDs, uint(id64))
			}
		}
	} else if month != "" {
		mode = "month"
	}

	// 手动指定场次或月份保留原筛选语义。自动待办与后台定时任务使用同一套条件。
	taggedSet := map[uint]bool{}
	if !includeTagged && mode != "pending" {
		var segSIDs []uint
		s.db.Model(&model.Segment{}).
			Where("score > ? AND shadow_hidden = ?", service.HideScoreThreshold, false).
			Distinct("session_id").Pluck("session_id", &segSIDs)
		for _, id := range segSIDs {
			taggedSet[id] = true
		}
		var jobSIDs []uint
		s.db.Model(&model.AIAnalysisJob{}).
			Where("status = ?", service.AIJobStatusDone).
			Distinct("session_id").Pluck("session_id", &jobSIDs)
		for _, id := range jobSIDs {
			taggedSet[id] = true
		}
	}

	var sessions []model.StreamSession
	now := time.Now()
	policy := service.DefaultSyncPolicy(30)
	q := s.db.WithContext(c.Request.Context()).Preload("Videos.Parts").Order("stream_date DESC, id DESC")
	switch mode {
	case "pending":
		if s.syncSvc != nil {
			policy = s.syncSvc.GetPolicy()
		}
		if !includeTagged {
			candidates, err := service.PendingAnalysisSessions(s.db.WithContext(c.Request.Context()), now, policy, true, limit)
			if queryFailed(c, err) {
				return
			}
			ids := make([]uint, 0, len(candidates))
			for _, sess := range candidates {
				ids = append(ids, sess.ID)
			}
			q = q.Where("id IN ?", ids)
		}

	case "sessions":
		if len(explicitIDs) == 0 {
			c.JSON(http.StatusOK, gin.H{"tasks": []visionTaskItem{}, "total": 0})
			return
		}
		q = q.Where("id IN ?", explicitIDs)
	case "month":
		q = q.Where("stream_date LIKE ?", month+"-%")
	}
	if err := q.Find(&sessions).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	tasks := make([]visionTaskItem, 0, len(sessions))
	for _, sess := range sessions {
		if !includeTagged && taggedSet[sess.ID] {
			continue
		}
		if len(sess.Videos) == 0 || (mode == "pending" && !service.ReadyForAnalysis(&sess, now, policy)) {
			continue
		}
		chosen := service.PickBestAnalysisVideo(sess.Videos, "")
		service.EnrichVideoTimeline(&chosen)

		// 若同一场次存在同源同版本的顺延串接视频链（如 2018 同日按游戏拆稿或多段断播官方回放），
		// 按 offset_sec 升序展开全部视频的分P至统一主时间轴，避免漏识别后半场视频。
		var chain []model.Video
		for _, v := range sess.Videos {
			if v.SourceType == chosen.SourceType && v.OwnerMID == chosen.OwnerMID && v.Variant == chosen.Variant {
				service.EnrichVideoTimeline(&v)
				chain = append(chain, v)
			}
		}
		sort.Slice(chain, func(i, j int) bool {
			if chain[i].OffsetSec != chain[j].OffsetSec {
				return chain[i].OffsetSec < chain[j].OffsetSec
			}
			return chain[i].ID < chain[j].ID
		})
		isSequentialChain := len(chain) >= 2
		if isSequentialChain {
			for k := 1; k < len(chain); k++ {
				prevEnd := chain[k-1].OffsetSec + float64(chain[k-1].Duration)
				if chain[k].OffsetSec < prevEnd-60 || chain[k].OffsetSec <= chain[k-1].OffsetSec+60 {
					isSequentialChain = false
					break
				}
			}
		}
		if !isSequentialChain {
			chain = []model.Video{chosen}
		}

		allTitles := make([]string, 0, len(sess.Videos)+1)
		seenTitle := map[string]bool{}
		for _, v := range sess.Videos {
			t := strings.TrimSpace(v.Title)
			if t != "" && !seenTitle[t] {
				seenTitle[t] = true
				allTitles = append(allTitles, t)
			}
		}
		if t := strings.TrimSpace(sess.Title); t != "" && !seenTitle[t] {
			allTitles = append(allTitles, t)
		}

		taskOffset := chain[0].OffsetSec
		taskDur := chain[0].Duration
		if isSequentialChain {
			taskOffset = 0
			last := chain[len(chain)-1]
			taskDur = int(last.OffsetSec) + last.Duration
		}

		parts := make([]visionTaskPart, 0, len(chosen.Parts)*len(chain))
		seqPage := 0
		for ci := range chain {
			v := &chain[ci]
			for _, p := range v.Parts {
				seqPage++
				var shot *bilibili.VideoshotData
				if strings.TrimSpace(p.VideoshotJSON) != "" {
					var parsed bilibili.VideoshotData
					if err := json.Unmarshal([]byte(p.VideoshotJSON), &parsed); err == nil && len(parsed.Images) > 0 {
						shot = &parsed
					}
				}
				startOff := p.StartOffset
				partPage := p.Page
				partTitle := p.PartTitle
				if isSequentialChain {
					startOff = int(v.OffsetSec) + p.StartOffset
					partPage = seqPage
					if strings.TrimSpace(v.Title) != "" {
						if strings.TrimSpace(partTitle) == "" {
							partTitle = v.Title
						} else {
							partTitle = v.Title + " · " + partTitle
						}
					}
				}
				parts = append(parts, visionTaskPart{
					BVID:        v.BVID,
					Page:        partPage,
					CID:         p.CID,
					Duration:    p.Duration,
					StartOffset: startOff,
					PartTitle:   partTitle,
					Videoshot:   shot,
				})
			}
		}

		tasks = append(tasks, visionTaskItem{
			SessionID:  sess.ID,
			StreamDate: sess.StreamDate,
			Title:      sess.Title,
			AllTitles:  allTitles,
			BVID:       chain[0].BVID,
			SourceType: chosen.SourceType,
			Variant:    chosen.Variant,
			Duration:   taskDur,
			OffsetSec:  taskOffset,
			Parts:      parts,
		})
		if mode != "sessions" && len(tasks) >= limit {
			break
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"mode":  mode,
		"total": len(tasks),
		"tasks": tasks,
	})
}

type visionGameExport struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	NameEN      string `json:"name_en"`
	Type        string `json:"type"`
	Platforms   string `json:"platforms,omitempty"`
	ParentID    *uint  `json:"parent_id,omitempty"`
	SteamAppID  *int64 `json:"steam_app_id,omitempty"`
	BangumiID   *int   `json:"bangumi_id,omitempty"`
	ReleaseDate string `json:"release_date"`
}

type visionIntervalExport struct {
	StartTime float64 `json:"start_time"`
	EndTime   float64 `json:"end_time"`
	GameID    uint    `json:"game_id"`
}

// GET /api/v1/admin/vision/labels
// 导出全量游戏目录与已确认时间轴区间（人工 segments 优先于 ai_analysis_jobs），供独立 vision-tagger 反哺参考指纹库（零 DB 直连）。
func (s *Server) handleAdminVisionLabels(c *gin.Context) {
	var dbGames []model.Game
	if err := s.db.Order("id ASC").Find(&dbGames).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	games := make(map[string]visionGameExport, len(dbGames))
	for _, g := range dbGames {
		games[strconv.FormatUint(uint64(g.ID), 10)] = visionGameExport{
			ID:          g.ID,
			Name:        g.Name,
			NameEN:      g.NameEN,
			Type:        g.Type,
			Platforms:   g.Platforms,
			ParentID:    g.ParentID,
			SteamAppID:  g.SteamAppID,
			BangumiID:   g.BangumiID,
			ReleaseDate: g.ReleaseDate,
		}
	}

	// 读取历史游戏合并重定向表（自动将旧 game_id 归一到最新保留 ID，供离线 vision-tagger 指纹库保持同步）
	var dbRedirs []model.GameIDRedirect
	_ = s.db.Find(&dbRedirs).Error
	redirMap := make(map[uint]uint, len(dbRedirs))
	redirExport := make(map[string]uint, len(dbRedirs))
	for _, r := range dbRedirs {
		if r.OldGameID > 0 && r.NewGameID > 0 && r.OldGameID != r.NewGameID {
			redirMap[r.OldGameID] = r.NewGameID
			redirExport[strconv.FormatUint(uint64(r.OldGameID), 10)] = r.NewGameID
		}
	}
	resolveGID := func(gid uint) uint {
		for hops := 0; hops < 8; hops++ {
			next, ok := redirMap[gid]
			if !ok || next == 0 || next == gid {
				break
			}
			gid = next
		}
		return gid
	}

	intervals := map[string][]visionIntervalExport{}
	hasHuman := map[uint]bool{}

	var segs []model.Segment
	if err := s.db.Where("shadow_hidden = ? AND score > ?", false, service.HideScoreThreshold).Find(&segs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	for _, seg := range segs {
		if seg.GameID == 0 || seg.EndTime <= seg.StartTime {
			continue
		}
		gid := resolveGID(seg.GameID)
		hasHuman[seg.SessionID] = true
		key := strconv.FormatUint(uint64(seg.SessionID), 10)
		intervals[key] = append(intervals[key], visionIntervalExport{
			StartTime: seg.StartTime,
			EndTime:   seg.EndTime,
			GameID:    gid,
		})
	}

	var jobs []model.AIAnalysisJob
	if err := s.db.Where("status = ?", service.AIJobStatusDone).Order("id ASC").Find(&jobs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	for _, job := range jobs {
		if hasHuman[job.SessionID] {
			continue
		}
		var drafts []model.AIDraftSegment
		if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
			continue
		}
		parsed := make([]visionIntervalExport, 0, len(drafts))
		for _, d := range drafts {
			if d.Status == service.AIDraftStatusDismissed || d.MatchedGameID == nil || *d.MatchedGameID == 0 {
				continue
			}
			if d.EndTime <= d.StartTime {
				continue
			}
			gid := resolveGID(*d.MatchedGameID)
			parsed = append(parsed, visionIntervalExport{
				StartTime: d.StartTime,
				EndTime:   d.EndTime,
				GameID:    gid,
			})
		}
		if len(parsed) > 0 {
			key := strconv.FormatUint(uint64(job.SessionID), 10)
			intervals[key] = parsed
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"games":     games,
		"intervals": intervals,
		"redirects": redirExport,
	})
}
