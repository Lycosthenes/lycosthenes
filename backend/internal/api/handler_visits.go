package api

import (
	"encoding/json/v2"
	"io"
	"mime"
	"net/http"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const visitBodyLimit = 1024

// 每类事件只接受其所需的字段。时间和来源由服务端填写。
func decodeVisit(body []byte) (observability.VisitEvent, bool) {
	var event observability.VisitEvent
	type visitHeader struct {
		EventID   string `json:"event_id"`
		EventKind string `json:"event_kind"`
	}
	var header visitHeader
	if err := json.Unmarshal(body, &header); err != nil || len(header.EventID) != 36 {
		return event, false
	}
	id, err := uuid.Parse(header.EventID)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 {
		return event, false
	}
	event.EventID, event.EventKind = id.String(), header.EventKind
	event.Client = observability.ClientWeb
	switch event.EventKind {
	case "game_open":
		var game struct {
			visitHeader
			GameID uint32 `json:"game_id"`
		}
		if err := json.Unmarshal(body, &game, json.RejectUnknownMembers(true)); err != nil || game.GameID == 0 {
			return event, false
		}
		event.GameID = uint(game.GameID)
	case "replay_open", "version_select":
		var replay struct {
			visitHeader
			SessionID uint32 `json:"session_id"`
			Variant   string `json:"variant"`
		}
		if err := json.Unmarshal(body, &replay, json.RejectUnknownMembers(true)); err != nil || replay.SessionID == 0 {
			return event, false
		}
		switch replay.Variant {
		case model.VariantOfficial, model.VariantClean, model.VariantDanmaku:
			event.SessionID, event.Variant = uint(replay.SessionID), replay.Variant
		default:
			return event, false
		}
	default:
		return event, false
	}
	return event, true
}

func visitTargetExists(db *gorm.DB, event observability.VisitEvent) (bool, error) {
	var count int64
	if event.EventKind == "game_open" {
		err := db.Model(&model.Game{}).Where("id = ?", event.GameID).Count(&count).Error
		return count > 0, err
	}
	source := model.SourceThirdParty
	if event.Variant == model.VariantOfficial {
		source = model.SourceOfficial
	}
	err := db.Model(&model.Video{}).Joins("JOIN stream_sessions s ON s.id = videos.session_id").
		Where("videos.session_id = ? AND videos.source_type = ? AND videos.variant = ?", event.SessionID, source, event.Variant).
		Count(&count).Error
	return count > 0, err
}

func (s *Server) handleReportVisit(c *gin.Context) {
	setPrivateNoStore(c)
	if c.GetHeader("DNT") == "1" || c.GetHeader("Sec-GPC") == "1" {
		c.Status(http.StatusNoContent)
		return
	}
	site := c.GetHeader("Sec-Fetch-Site")
	if requestClient(c) != observability.ClientWeb || (site != "" && site != "same-origin") {
		c.Status(http.StatusForbidden)
		return
	}
	if !s.visitLimiter.allow(s.hashClientIP(c)) {
		c.Status(http.StatusTooManyRequests)
		return
	}
	if contentType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type")); err != nil || contentType != gin.MIMEJSON {
		c.Status(http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, visitBodyLimit+1))
	if len(body) > visitBodyLimit {
		c.Status(http.StatusRequestEntityTooLarge)
		return
	}
	event, valid := decodeVisit(body)
	if err != nil || !valid {
		c.Status(http.StatusBadRequest)
		return
	}
	ctx := c.Request.Context()
	found, err := visitTargetExists(s.db.WithContext(ctx), event)
	if queryFailed(c, err) {
		return
	}
	if !found {
		c.Status(http.StatusBadRequest)
		return
	}
	event.OccurredMS = time.Now().UnixMilli()
	if !writeFailed(c, observability.AddVisit(ctx, s.db, event)) {
		c.Status(http.StatusNoContent)
	}
}

func (s *Server) handleVisitOverview(c *gin.Context) {
	window, ok := monitorWindow(c.DefaultQuery("range", "24h"))
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的统计时段"})
		return
	}
	stats, err := observability.ReadVisits(c.Request.Context(), s.db, time.Now(), window)
	if !queryFailed(c, err) {
		c.JSON(http.StatusOK, stats)
	}
}
