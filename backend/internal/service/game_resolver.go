package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/steam"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// matchDraftToLibraries 将 AI 识别出的游戏名称自动匹配到本地库 / Steam / Bangumi 多平台（不写入库，仅做草稿预览）
func (a *AIAutoTagService) matchDraftToLibraries(ctx context.Context, seg aiRawSegment, localGames []model.Game) model.AIDraftSegment {
	d := model.AIDraftSegment{
		ID:         uuid.NewString(),
		StartTime:  seg.StartTime,
		EndTime:    seg.EndTime,
		Kind:       seg.Kind,
		GameName:   seg.GameName,
		Platform:   seg.Platform,
		SubTag:     seg.SubTag,
		Note:       seg.Note,
		Confidence: seg.Confidence,
		Evidence:   seg.Evidence,
		Status:     AIDraftStatusPending,
	}

	nameLow := strings.ToLower(strings.TrimSpace(seg.GameName))

	// 1. 本地库精确/别名匹配
	var bestLocal *model.Game
	for i := range localGames {
		g := &localGames[i]
		if strings.ToLower(strings.TrimSpace(g.Name)) == nameLow ||
			(g.NameEN != "" && strings.ToLower(strings.TrimSpace(g.NameEN)) == nameLow) {
			bestLocal = g
			break
		}
	}
	if bestLocal == nil {
		for i := range localGames {
			g := &localGames[i]
			for _, al := range strings.Split(g.Aliases, ",") {
				al = strings.ToLower(strings.TrimSpace(al))
				if al != "" && (al == nameLow || (seg.Kind == "category" && strings.Contains(nameLow, al))) {
					bestLocal = g
					break
				}
			}
			if bestLocal != nil {
				break
			}
		}
	}
	// 常规环节兜底归入三个预置环节之一
	if bestLocal == nil && seg.Kind == "category" {
		for i := range localGames {
			g := &localGames[i]
			if g.Type != model.GameTypeCategory {
				continue
			}
			if (strings.Contains(nameLow, "休息") || strings.Contains(nameLow, "待机") || strings.Contains(nameLow, "等待") || strings.Contains(nameLow, "黑屏")) && strings.Contains(g.Name, "待机") {
				bestLocal = g
				break
			}
			if (strings.Contains(nameLow, "视频") || strings.Contains(nameLow, "鉴赏") || strings.Contains(nameLow, "切片")) && strings.Contains(g.Name, "视频") {
				bestLocal = g
				break
			}
			if strings.Contains(g.Name, "杂谈") {
				bestLocal = g
			}
		}
	}

	if bestLocal != nil {
		id := bestLocal.ID
		d.MatchSource = "local"
		d.MatchedGameID = &id
		gCopy := *bestLocal
		d.MatchedGame = &gCopy
		d.SuggestedName = bestLocal.Name
		d.SuggestedHeaderImg = bestLocal.HeaderImage
		d.SuggestedPlatforms = bestLocal.Platforms
		return d
	}

	// 如果是低置信度“未知xxx”，不乱搜外部库，直接留给人工确认
	if strings.Contains(seg.GameName, "未知") || seg.Confidence < 45 {
		d.MatchSource = "custom"
		d.SuggestedName = seg.GameName
		d.SuggestedPlatforms = seg.Platform
		return d
	}

	platLow := strings.ToLower(seg.Platform)
	isConsole := platLow == "switch" || platLow == "psv" || platLow == "xbox" ||
		platLow == "ps5" || platLow == "ps4" || platLow == "psp" ||
		platLow == "3ds" || platLow == "nds" || platLow == "gba" || platLow == "手游"

	// 2. 非主机平台优先检索 Steam 商店
	if !isConsole {
		if items, err := a.steam.SearchStore(ctx, seg.GameName); err == nil && len(items) > 0 {
			top := items[0]
			appid := top.AppID
			d.MatchSource = "steam"
			d.SuggestedSteamAppID = &appid
			d.SuggestedName = top.Name
			d.SuggestedHeaderImg = top.HeaderImage
			if detail, detErr := a.steam.GetAppDetails(ctx, appid); detErr == nil && detail.HeaderImage != "" {
				d.SuggestedHeaderImg = detail.HeaderImage
			}
			d.SuggestedPlatforms = "Steam"
			return d
		}
	}

	// 3. 主机平台或 Steam 未命中 → 检索 Bangumi 多平台游戏库
	bgmItems := a.steam.SearchBangumiGames(ctx, seg.GameName, seg.Platform)
	if len(bgmItems) == 0 && seg.Platform != "" {
		bgmItems = a.steam.SearchBangumiGames(ctx, seg.GameName, "")
	}
	if len(bgmItems) > 0 {
		top := bgmItems[0]
		bid := top.BangumiID
		d.MatchSource = "bangumi"
		d.SuggestedBangumiID = &bid
		d.SuggestedName = top.Name
		d.SuggestedNameEN = top.NameEN
		d.SuggestedHeaderImg = top.HeaderImage
		d.SuggestedRelease = top.ReleaseDate
		if len(top.Platforms) > 0 {
			d.SuggestedPlatforms = strings.Join(top.Platforms, ",")
		} else {
			d.SuggestedPlatforms = seg.Platform
		}
		if len(top.Genres) > 0 {
			d.SuggestedGenres = strings.Join(top.Genres, ",")
		}
		return d
	}

	// 4. 兜底为自定义非 Steam 条目
	d.MatchSource = "custom"
	d.SuggestedName = seg.GameName
	d.SuggestedPlatforms = seg.Platform
	return d
}

type AdoptDraftsResult struct {
	AdoptedCount int                  `json:"adopted_count"`
	Segments     []model.Segment      `json:"segments"`
	Job          *model.AIAnalysisJob `json:"job"`
}

// AdoptDrafts 将指定草稿（draftIDs 为空则采纳全部待审核草稿）正式写入 segments 表（需要时自动建档 Steam/Bangumi/自定义游戏）
func (a *AIAutoTagService) AdoptDrafts(
	ctx context.Context,
	sessionID uint,
	draftIDs []string,
	minConfidence int,
	pubUserID string,
	nickname string,
	isAdmin bool,
) (*AdoptDraftsResult, error) {
	job, err := a.GetLatestJob(sessionID)
	if err != nil {
		return nil, err
	}
	if job == nil || len(job.Drafts) == 0 {
		return nil, errors.New("当前直播场次尚无 AI 分析草稿")
	}

	wantSet := make(map[string]bool)
	for _, id := range draftIDs {
		if strings.TrimSpace(id) != "" {
			wantSet[strings.TrimSpace(id)] = true
		}
	}

	var createdSegs []model.Segment
	changed := false

	for i := range job.Drafts {
		d := &job.Drafts[i]
		if d.Status != AIDraftStatusPending {
			continue
		}
		if len(wantSet) > 0 && !wantSet[d.ID] {
			continue
		}
		if len(wantSet) == 0 && minConfidence > 0 && d.Confidence < minConfidence {
			continue
		}
		if d.EndTime <= d.StartTime+3 {
			continue
		}
		if d.MatchedGameID == nil && isUnconfirmedPlaceholderName(d.GameName) {
			// 未指定对应游戏的未知草稿跳过批量采纳，保留在草稿箱等待人工点「指定游戏」
			continue
		}

		game, gErr := a.ensureDraftGame(ctx, d)
		if gErr != nil || game == nil {
			continue
		}
		gid := game.ID
		d.MatchedGameID = &gid
		d.MatchedGame = game

		noteText := strings.TrimSpace(d.Note)
		if noteText == "" {
			noteText = "AI 识别 · 人工确认"
		}

		seg := model.Segment{
			UUID:        uuid.NewString(),
			SessionID:   sessionID,
			BVID:        job.BVID,
			StartTime:   d.StartTime,
			EndTime:     d.EndTime,
			GameID:      game.ID,
			SubTag:      strings.TrimSpace(d.SubTag),
			Note:        noteText,
			SubmitterID: pubUserID,
			Upvotes:     1,
			Downvotes:   0,
			Score:       1,
			Locked:      isAdmin,
		}

		txErr := a.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&seg).Error; err != nil {
				return err
			}
			vote := model.SegmentVote{
				SegmentUUID: seg.UUID,
				UserID:      pubUserID,
				Direction:   1,
			}
			_ = tx.Create(&vote).Error
			var contrib model.Contributor
			if err := tx.Where("user_id = ?", pubUserID).First(&contrib).Error; err != nil {
				contrib = model.Contributor{
					UserID:        pubUserID,
					Nickname:      strings.TrimSpace(nickname),
					Reputation:    1,
					TotalSegments: 1,
				}
				_ = tx.Create(&contrib).Error
			} else {
				updates := map[string]any{
					"reputation":     gorm.Expr("reputation + ?", 1),
					"total_segments": gorm.Expr("total_segments + ?", 1),
				}
				if strings.TrimSpace(nickname) != "" {
					updates["nickname"] = strings.TrimSpace(nickname)
				}
				_ = tx.Model(&contrib).Updates(updates).Error
			}
			return nil
		})
		if txErr != nil {
			continue
		}

		seg.Game = game
		seg.Adopted = true
		d.Status = AIDraftStatusAdopted
		d.AdoptedSegmentUUID = seg.UUID
		createdSegs = append(createdSegs, seg)
		changed = true
	}

	if changed {
		raw, _ := json.Marshal(job.Drafts)
		job.DraftsJSON = string(raw)
		_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", job.ID).Update("drafts_json", job.DraftsJSON).Error
		a.consensus.InvalidateSession(sessionID)
	}

	return &AdoptDraftsResult{
		AdoptedCount: len(createdSegs),
		Segments:     createdSegs,
		Job:          job,
	}, nil
}

func (a *AIAutoTagService) ensureDraftGame(ctx context.Context, d *model.AIDraftSegment) (*model.Game, error) {
	// 1. 已有本地 game_id
	if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
		var g model.Game
		if err := a.db.Preload("Parent").First(&g, *d.MatchedGameID).Error; err == nil {
			return &g, nil
		}
	}

	// 2. Steam 候选入库
	if d.SuggestedSteamAppID != nil && *d.SuggestedSteamAppID > 0 {
		appid := *d.SuggestedSteamAppID
		var existing model.Game
		if err := a.db.Where("steam_app_id = ?", appid).First(&existing).Error; err == nil {
			return &existing, nil
		}
		name := strings.TrimSpace(d.SuggestedName)
		if name == "" {
			name = d.GameName
		}
		g := model.Game{
			Type:        model.GameTypeSteam,
			SteamAppID:  &appid,
			Platforms:   "Steam",
			Name:        name,
			HeaderImage: steam.HeaderURL(appid),
			Color:       "#3b82f6",
		}
		if details, err := a.steam.GetAppDetails(ctx, appid); err == nil {
			if details.Name != "" {
				g.Name = details.Name
			}
			if details.HeaderImage != "" {
				g.HeaderImage = details.HeaderImage
			}
			if len(details.Genres) > 0 {
				g.Genres = strings.Join(details.Genres, ",")
			}
			g.ReleaseDate = details.ReleaseDate
		}
		if err := a.db.Create(&g).Error; err == nil {
			return &g, nil
		}
	}

	// 3. Bangumi / 自定义条目入库（按 BangumiID 或名称防重）
	name := strings.TrimSpace(d.SuggestedName)
	if name == "" {
		name = strings.TrimSpace(d.GameName)
	}
	var existing model.Game
	if d.SuggestedBangumiID != nil && *d.SuggestedBangumiID > 0 {
		if err := a.db.Where("bangumi_id = ?", *d.SuggestedBangumiID).First(&existing).Error; err == nil {
			return &existing, nil
		}
	}
	if err := a.db.Where("name = ?", name).First(&existing).Error; err == nil {
		return &existing, nil
	}

	platforms := strings.TrimSpace(d.SuggestedPlatforms)
	if platforms == "" {
		platforms = strings.TrimSpace(d.Platform)
	}
	genres := strings.TrimSpace(d.SuggestedGenres)
	if genres == "" {
		if platforms != "" {
			genres = strings.Split(platforms, ",")[0] + " 游戏"
		} else {
			genres = "非Steam游戏"
		}
	}
	g := model.Game{
		Type:        model.GameTypeNonSteam,
		ParentID:    d.SuggestedParentID,
		SubKind:     d.SuggestedSubKind,
		Platforms:   platforms,
		BangumiID:   d.SuggestedBangumiID,
		Name:        name,
		NameEN:      strings.TrimSpace(d.SuggestedNameEN),
		Genres:      genres,
		ReleaseDate: strings.TrimSpace(d.SuggestedRelease),
		HeaderImage: strings.TrimSpace(d.SuggestedHeaderImg),
		Color:       "#8b5cf6",
	}
	if err := a.db.Create(&g).Error; err != nil {
		return nil, err
	}
	return &g, nil
}

// DismissDraft 忽略某条 AI 草稿
func (a *AIAutoTagService) DismissDraft(sessionID uint, draftID string) (*model.AIAnalysisJob, error) {
	job, err := a.GetLatestJob(sessionID)
	if err != nil || job == nil {
		return nil, errors.New("未找到 AI 草稿")
	}
	found := false
	for i := range job.Drafts {
		if job.Drafts[i].ID == draftID {
			job.Drafts[i].Status = AIDraftStatusDismissed
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("草稿条目不存在")
	}
	raw, _ := json.Marshal(job.Drafts)
	_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", job.ID).Update("drafts_json", string(raw)).Error
	return job, nil
}

// UpdateDraft 允许人工在工作台预览中直接微调草稿时间、绑定游戏或玩法标签，再点击一键采纳
func (a *AIAutoTagService) UpdateDraft(sessionID uint, draftID string, startTime, endTime *float64, gameID *uint, subTag, note *string) (*model.AIAnalysisJob, error) {
	job, err := a.GetLatestJob(sessionID)
	if err != nil || job == nil {
		return nil, errors.New("未找到 AI 草稿")
	}
	found := false
	for i := range job.Drafts {
		if job.Drafts[i].ID == draftID {
			if startTime != nil {
				job.Drafts[i].StartTime = *startTime
			}
			if endTime != nil {
				job.Drafts[i].EndTime = *endTime
			}
			if gameID != nil && *gameID > 0 {
				var g model.Game
				if err := a.db.Preload("Parent").First(&g, *gameID).Error; err == nil {
					gid := g.ID
					job.Drafts[i].MatchedGameID = &gid
					job.Drafts[i].MatchedGame = &g
					job.Drafts[i].MatchSource = "local"
					job.Drafts[i].GameName = g.Name
					job.Drafts[i].SuggestedName = g.Name
					job.Drafts[i].SuggestedHeaderImg = g.HeaderImage
					job.Drafts[i].SuggestedPlatforms = g.Platforms
				}
			}
			if subTag != nil {
				job.Drafts[i].SubTag = strings.TrimSpace(*subTag)
			}
			if note != nil {
				job.Drafts[i].Note = strings.TrimSpace(*note)
			}
			if job.Drafts[i].Status == AIDraftStatusDismissed {
				job.Drafts[i].Status = AIDraftStatusPending
			}
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("草稿条目不存在")
	}
	raw, _ := json.Marshal(job.Drafts)
	_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", job.ID).Update("drafts_json", string(raw)).Error
	return job, nil
}
