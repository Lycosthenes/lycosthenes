package bilibili

import (
	"context"
	"encoding/json"
	"fmt"
)

const (
	// MedialistTypeSpace 对应 UP 主「全部投稿」播放列表（免 WBI、免 Cookie、含完整分P列表！）
	MedialistTypeSpace = 1
	// MedialistTypeSeries 对应 UP 主指定「系列 Series」播放列表（如 13046 的 266150 直播回放系列）
	MedialistTypeSeries = 5
)

type MedialistPage struct {
	Items      []*VideoViewData
	LastOID    int64
	HasMore    bool
	TotalCount int
}

// ListMedialistResources 免 WBI、免 Cookie 批量获取 UP 主空间全部投稿 (type=1, bizID=mid)
// 或指定系列合集 (type=5, bizID=series_id)，单次请求直接返回最多 20 条视频及每条视频的完整分P(CID/标题/时长)！
// 传入 cursorOID > 0 时将从该 oid 向更早的历史记录翻页。
func (c *Client) ListMedialistResources(
	ctx context.Context,
	listType int,
	bizID int64,
	cursorOID int64,
	pageSize int,
) (*MedialistPage, error) {
	if pageSize <= 0 || pageSize > 20 {
		pageSize = 20
	}

	u := fmt.Sprintf(
		"https://api.bilibili.com/x/v2/medialist/resource/list?type=%d&biz_id=%d&ps=%d&direction=false&sort_field=1&tid=0",
		listType, bizID, pageSize,
	)
	if cursorOID > 0 {
		u += fmt.Sprintf("&oid=%d&otype=2", cursorOID)
	}

	body, err := c.doGet(ctx, u)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			HasMore    bool `json:"has_more"`
			TotalCount int  `json:"total_count"`
			MediaList  []struct {
				ID       int64  `json:"id"`
				BVID     string `json:"bv_id"`
				Title    string `json:"title"`
				Cover    string `json:"cover"`
				Duration int    `json:"duration"`
				PubTime  int64  `json:"pubtime"`
				Upper    struct {
					MID  int64  `json:"mid"`
					Name string `json:"name"`
					Face string `json:"face"`
				} `json:"upper"`
				Pages []struct {
					ID       int64  `json:"id"` // 对应分P的 CID
					Page     int    `json:"page"`
					Title    string `json:"title"`
					Duration int    `json:"duration"`
				} `json:"pages"`
			} `json:"media_list"`
		} `json:"data"`
	}

	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("bilibili medialist error (%d): %s", resp.Code, resp.Message)
	}

	page := &MedialistPage{
		Items:      make([]*VideoViewData, 0, len(resp.Data.MediaList)),
		HasMore:    resp.Data.HasMore,
		TotalCount: resp.Data.TotalCount,
	}

	for _, m := range resp.Data.MediaList {
		if m.ID > 0 {
			page.LastOID = m.ID
		}
		// B站 medialist 带 oid 翻页时，返回列表第 1 项通常是上一页末尾的 cursorOID 本身，自动去重跳过
		if cursorOID > 0 && m.ID == cursorOID {
			continue
		}
		if m.BVID == "" {
			continue
		}

		v := &VideoViewData{
			BVID:     m.BVID,
			AID:      m.ID,
			Videos:   len(m.Pages),
			Pic:      NormalizeImageURL(m.Cover),
			Title:    m.Title,
			PubDate:  m.PubTime,
			Duration: m.Duration,
		}
		v.Owner.MID = m.Upper.MID
		v.Owner.Name = m.Upper.Name
		v.Owner.Face = NormalizeImageURL(m.Upper.Face)

		for _, p := range m.Pages {
			if p.ID <= 0 {
				continue
			}
			v.Pages = append(v.Pages, struct {
				CID      int64  `json:"cid"`
				Page     int    `json:"page"`
				Part     string `json:"part"`
				Duration int    `json:"duration"`
			}{
				CID:      p.ID,
				Page:     p.Page,
				Part:     p.Title,
				Duration: p.Duration,
			})
		}
		page.Items = append(page.Items, v)
	}

	if len(resp.Data.MediaList) == 0 || (cursorOID > 0 && len(page.Items) == 0) {
		page.HasMore = false
	}

	return page, nil
}
