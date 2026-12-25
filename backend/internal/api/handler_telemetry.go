package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const uiPrefFeatureGameTimeline = "game_timeline_view"

type reportUIPreferenceReq struct {
	ClientID       string `json:"client_id"`
	Feature        string `json:"feature"`
	Choice         string `json:"choice"`
	InitialChoice  string `json:"initial_choice"`
	Device         string `json:"device"`
	IsManualSwitch bool   `json:"is_manual_switch"`
}

func isValidTimelineChoice(v string) bool {
	return v == "rail" || v == "heatmap"
}

func isValidTelemetryDevice(v string) bool {
	return v == "desktop" || v == "mobile"
}

func (s *Server) hashTelemetryClient(feature, clientID string) string {
	sum := sha256.Sum256([]byte("ui-pref-v1:" + s.ipHashSalt + ":" + feature + ":" + clientID))
	return hex.EncodeToString(sum[:16])
}

// handleReportUIPreference 接收访客对 UI 视图方案（如游戏时间线：光轨 vs 热力尺）的匿名去重偏好上报
// 仅接收白名单枚举，按 (feature, client_hash) UPSERT，绝不存明文 IP 或原始 client_id
func (s *Server) handleReportUIPreference(c *gin.Context) {
	var req reportUIPreferenceReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload"})
		return
	}

	feature := strings.TrimSpace(req.Feature)
	if feature == "" {
		feature = uiPrefFeatureGameTimeline
	}
	if feature != uiPrefFeatureGameTimeline {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported feature"})
		return
	}

	choice := strings.TrimSpace(req.Choice)
	if !isValidTimelineChoice(choice) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid choice"})
		return
	}

	initialChoice := strings.TrimSpace(req.InitialChoice)
	if !isValidTimelineChoice(initialChoice) {
		initialChoice = choice
	}

	device := strings.TrimSpace(req.Device)
	if !isValidTelemetryDevice(device) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid device"})
		return
	}

	clientID := strings.TrimSpace(req.ClientID)
	if len(clientID) < 6 || len(clientID) > 96 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid client_id"})
		return
	}

	clientHash := s.hashTelemetryClient(feature, clientID)
	ipHash := s.hashClientIP(c)
	now := time.Now()

	var existing model.UIPreferenceStat
	err := s.db.Where("feature = ? AND client_hash = ?", feature, clientHash).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		rec := model.UIPreferenceStat{
			Feature:       feature,
			ClientHash:    clientHash,
			InitialChoice: initialChoice,
			CurrentChoice: choice,
			Device:        device,
			SwitchCount:   0,
			IPHash:        ipHash,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if req.IsManualSwitch {
			rec.SwitchCount = 1
		}
		if err := s.db.Create(&rec).Error; err != nil {
			// 并发竞态下回退为更新
			_ = s.db.Model(&model.UIPreferenceStat{}).
				Where("feature = ? AND client_hash = ?", feature, clientHash).
				Updates(map[string]any{
					"current_choice": choice,
					"device":         device,
					"ip_hash":        ipHash,
					"updated_at":     now,
				}).Error
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db error"})
		return
	}

	updates := map[string]any{
		"device":     device,
		"ip_hash":    ipHash,
		"updated_at": now,
	}
	if existing.CurrentChoice != choice {
		updates["current_choice"] = choice
		if req.IsManualSwitch {
			updates["switch_count"] = existing.SwitchCount + 1
		}
	}
	if err := s.db.Model(&model.UIPreferenceStat{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db update error"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type uiPreferenceBucket struct {
	TotalUV        int `json:"total_uv"`
	RailUV         int `json:"rail_uv"`
	HeatmapUV      int `json:"heatmap_uv"`
	RailPct        int `json:"rail_pct"`
	HeatmapPct     int `json:"heatmap_pct"`
	InitialRailUV  int `json:"initial_rail_uv"`
	InitialHeatUV  int `json:"initial_heatmap_uv"`
	RailToHeatmap  int `json:"rail_to_heatmap"`
	HeatmapToRail  int `json:"heatmap_to_rail"`
	ManualSwitchUV int `json:"manual_switch_uv"`
	Recent7dUV     int `json:"recent_7d_uv"`
}

func summarizeUIPreferenceRows(rows []model.UIPreferenceStat, cutoff7d time.Time) uiPreferenceBucket {
	var b uiPreferenceBucket
	b.TotalUV = len(rows)
	for _, r := range rows {
		if r.CurrentChoice == "rail" {
			b.RailUV++
		} else if r.CurrentChoice == "heatmap" {
			b.HeatmapUV++
		}
		if r.InitialChoice == "rail" {
			b.InitialRailUV++
			if r.CurrentChoice == "heatmap" {
				b.RailToHeatmap++
			}
		} else if r.InitialChoice == "heatmap" {
			b.InitialHeatUV++
			if r.CurrentChoice == "rail" {
				b.HeatmapToRail++
			}
		}
		if r.SwitchCount > 0 {
			b.ManualSwitchUV++
		}
		if !r.UpdatedAt.Before(cutoff7d) {
			b.Recent7dUV++
		}
	}
	if b.TotalUV > 0 {
		b.RailPct = int(math.Round(float64(b.RailUV) * 100.0 / float64(b.TotalUV)))
		b.HeatmapPct = 100 - b.RailPct
	}
	return b
}

// handleAdminGetUIPreferenceStats 仅限本地管理端口（:8081）：返回去重 UV 的桌面/手机端视图偏好与主动切走净流向
func (s *Server) handleAdminGetUIPreferenceStats(c *gin.Context) {
	feature := strings.TrimSpace(c.Query("feature"))
	if feature == "" {
		feature = uiPrefFeatureGameTimeline
	}

	var rows []model.UIPreferenceStat
	if err := s.db.Where("feature = ?", feature).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query preference stats"})
		return
	}

	cutoff7d := time.Now().AddDate(0, 0, -7)
	var desktopRows, mobileRows []model.UIPreferenceStat
	for _, r := range rows {
		if r.Device == "mobile" {
			mobileRows = append(mobileRows, r)
		} else {
			desktopRows = append(desktopRows, r)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"feature":      feature,
		"generated_at": time.Now().Format(time.RFC3339),
		"overall":      summarizeUIPreferenceRows(rows, cutoff7d),
		"desktop":      summarizeUIPreferenceRows(desktopRows, cutoff7d),
		"mobile":       summarizeUIPreferenceRows(mobileRows, cutoff7d),
	})
}
