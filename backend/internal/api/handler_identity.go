package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	SettingKeyAdminToken = "admin_token"
	SettingKeyIPHashSalt = "ip_hash_salt"
)

// hashClientIP 对客户端 IP 做加盐 SHA-256（绝不落库明文 IP），用于同 IP 防无痕多开刷票
func (s *Server) hashClientIP(c *gin.Context) string {
	ip := strings.TrimSpace(c.ClientIP())
	if ip == "" {
		ip = "unknown"
	}
	sum := sha256.Sum256([]byte("ip-v1:" + s.ipHashSalt + ":" + ip))
	return hex.EncodeToString(sum[:16]) // 32 hex chars 足够防碰撞且便于后台展示前缀
}

func (s *Server) getOrInitContributor(tx *gorm.DB, pubUserID, nickname, ipHash string) (*model.Contributor, error) {
	var contrib model.Contributor
	err := tx.Where("user_id = ?", pubUserID).First(&contrib).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		contrib = model.Contributor{
			UserID:     pubUserID,
			Nickname:   strings.TrimSpace(nickname),
			TrustLevel: model.TrustNewbie,
			Reputation: 0,
			LastIPHash: ipHash,
		}
		if err := tx.Create(&contrib).Error; err != nil {
			return nil, err
		}
		return &contrib, nil
	}
	changed := false
	if nick := strings.TrimSpace(nickname); nick != "" && nick != contrib.Nickname {
		contrib.Nickname = nick
		changed = true
	}
	if ipHash != "" && ipHash != contrib.LastIPHash {
		contrib.LastIPHash = ipHash
		changed = true
	}
	// 自动晋升：绑定过云端账号或信誉分 >= 3 自动升级为 Lv.1 常规贡献者
	if contrib.TrustLevel == model.TrustNewbie && (contrib.AccountHandleHash != "" || contrib.Reputation >= 3) {
		contrib.TrustLevel = model.TrustRegular
		changed = true
	}
	if changed {
		if err := tx.Save(&contrib).Error; err != nil {
			return nil, err
		}
	}
	return &contrib, nil
}

// computeVoteWeight 按信任等级计算单票权重（Lv.0 新手极低权重，废除小号恶意踩票）
func computeVoteWeight(trustLevel int, isAdmin bool, direction int) int {
	if isAdmin || trustLevel >= model.TrustAdmin {
		return 10
	}
	switch trustLevel {
	case model.TrustTrusted:
		return 6
	case model.TrustRegular:
		return 2
	default:
		// Lv.0 新手：赞/踩均仅计 1 权重（无法单人把正常 2 权重切片踩到 HideScoreThreshold=-4 以下）
		return 1
	}
}

// checkNewbieQuota 对 Lv.0 新手执行沙盒限速（每小时最多 8 条切片 / 25 次投票）
func (s *Server) checkNewbieQuota(pubUserID string, isSegment bool) error {
	since := time.Now().Add(-1 * time.Hour)
	if isSegment {
		var cnt int64
		s.db.Model(&model.Segment{}).Where("submitter_id = ? AND created_at > ?", pubUserID, since).Count(&cnt)
		if cnt >= 8 {
			return errors.New("新手身份（Lv.0）每小时最多提交 8 条切片；绑定跨设备账号或获赞晋升 Lv.1 后可解除限制")
		}
		return nil
	}
	var cnt int64
	s.db.Model(&model.SegmentVote{}).Where("user_id = ? AND updated_at > ?", pubUserID, since).Count(&cnt)
	if cnt >= 25 {
		return errors.New("新手身份（Lv.0）每小时最多投票 25 次；绑定跨设备账号晋升 Lv.1 后可解除限制")
	}
	return nil
}

// recalcSegmentVotes 按“排除 shadow_hidden + 同一 IP 哈希 24 小时内对同切片仅计最高权重 1 票”规则重算切片共识分
func recalcSegmentVotes(tx *gorm.DB, seg *model.Segment) error {
	var votes []model.SegmentVote
	if err := tx.Where("segment_uuid = ? AND shadow_hidden = ?", seg.UUID, false).
		Order("weight DESC, updated_at DESC").Find(&votes).Error; err != nil {
		return err
	}

	seenIP := make(map[string]bool)
	upCnt := 0
	downCnt := 0
	score := 0
	cutoff := time.Now().Add(-24 * time.Hour)

	for _, v := range votes {
		w := v.Weight
		if w <= 0 {
			w = 2
		}
		// 同一 IP 哈希在 24 小时内换多个匿名 ID 刷同一条切片时，只计权重最高的那 1 票
		if v.IPHash != "" && v.UpdatedAt.After(cutoff) {
			if seenIP[v.IPHash] {
				continue
			}
			seenIP[v.IPHash] = true
		}
		if v.Direction > 0 {
			upCnt++
			score += w
		} else if v.Direction < 0 {
			downCnt++
			score -= w
		}
	}

	seg.Upvotes = upCnt
	seg.Downvotes = downCnt
	seg.Score = score
	return tx.Save(seg).Error
}

func hashAccountHandle(handle string) string {
	norm := strings.ToLower(strings.TrimSpace(handle))
	sum := sha256.Sum256([]byte("acct-handle-v1:" + norm))
	return hex.EncodeToString(sum[:])
}

func maskAccountHandle(handle string) string {
	h := strings.TrimSpace(handle)
	if idx := strings.Index(h, "@"); idx > 0 {
		name := h[:idx]
		domain := h[idx:]
		if len(name) <= 2 {
			return name[:1] + "***" + domain
		}
		return name[:2] + "***" + domain
	}
	runes := []rune(h)
	if len(runes) <= 2 {
		return string(runes[:1]) + "***"
	}
	if len(runes) <= 4 {
		return string(runes[:1]) + "***" + string(runes[len(runes)-1:])
	}
	return string(runes[:2]) + "***" + string(runes[len(runes)-2:])
}

// deriveVaultKey 使用多轮迭代 SHA-256（兼容纯 Go 无外部依赖）派生 AES-256 密钥
func deriveVaultKey(handleNorm, passphrase string) []byte {
	state := sha256.Sum256([]byte("bclip-vault-v1:" + handleNorm + ":" + passphrase))
	for i := 0; i < 60000; i++ {
		h := sha256.New()
		h.Write(state[:])
		h.Write([]byte(handleNorm))
		copy(state[:], h.Sum(nil))
	}
	return state[:]
}

func encryptPrivateID(handleNorm, passphrase, privateID string) (string, error) {
	key := deriveVaultKey(handleNorm, passphrase)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nonce, nonce, []byte(privateID), []byte(handleNorm))
	return base64.StdEncoding.EncodeToString(ct), nil
}

func decryptPrivateID(handleNorm, passphrase, encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	key := deriveVaultKey(handleNorm, passphrase)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("invalid vault data")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	pt, err := gcm.Open(nil, nonce, ct, []byte(handleNorm))
	if err != nil {
		return "", errors.New("账号或恢复密码不正确")
	}
	return string(pt), nil
}

// GET /api/v1/identity/me — 获取当前用户的公钥身份、信誉等级与绑定状态
func (s *Server) handleIdentityMe(c *gin.Context) {
	setPrivateNoStore(c)
	pubUserID := s.extractPublicUserID(c)
	admin := s.isAdmin(c)
	if pubUserID == "" {
		c.JSON(http.StatusOK, gin.H{
			"public_user_id": "",
			"trust_level":    0,
			"is_admin":       admin,
		})
		return
	}
	var contrib model.Contributor
	if err := s.db.Where("user_id = ?", pubUserID).First(&contrib).Error; err != nil {
		c.JSON(http.StatusOK, gin.H{
			"public_user_id": pubUserID,
			"nickname":       "",
			"trust_level":    0,
			"reputation":     0,
			"total_segments": 0,
			"total_votes":    0,
			"account_masked": "",
			"is_admin":       admin,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"public_user_id": contrib.UserID,
		"nickname":       contrib.Nickname,
		"trust_level":    contrib.TrustLevel,
		"reputation":     contrib.Reputation,
		"total_segments": contrib.TotalSegments,
		"total_votes":    contrib.TotalVotes,
		"account_masked": contrib.AccountMasked,
		"is_admin":       admin,
	})
}

// POST /api/v1/identity/bind — 将当前匿名 PrivateUserID 用 AES-256-GCM 加密绑定到「邮箱/用户名 + 恢复密码」，换电脑可无缝找回同一身份
func (s *Server) handleIdentityBind(c *gin.Context) {
	priv := strings.TrimSpace(c.GetHeader("X-Private-User-ID"))
	if len(priv) < 8 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少有效的 X-Private-User-ID"})
		return
	}
	pubUserID := service.HashPrivateUserID(priv)

	var req struct {
		AccountHandle string `json:"account_handle" binding:"required"`
		Passphrase    string `json:"passphrase" binding:"required"`
		Nickname      string `json:"nickname"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写账号（邮箱或唯一用户名）与恢复密码"})
		return
	}
	handleNorm := strings.ToLower(strings.TrimSpace(req.AccountHandle))
	if len(handleNorm) < 3 || len(handleNorm) > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "账号长度需在 3~100 个字符之间"})
		return
	}
	if len(req.Passphrase) < 6 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "恢复密码至少需要 6 位字符"})
		return
	}

	hHash := hashAccountHandle(handleNorm)
	// 检查是否已被其他用户占用
	var existing model.Contributor
	if err := s.db.Where("account_handle_hash = ? AND user_id != ?", hHash, pubUserID).First(&existing).Error; err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "该邮箱/账号已被其他身份绑定；若这是你本人，请切换到「从云端找回身份」"})
		return
	}

	vault, err := encryptPrivateID(handleNorm, req.Passphrase, priv)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加密身份凭据失败"})
		return
	}

	ipHash := s.hashClientIP(c)
	var contrib *model.Contributor
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var e error
		contrib, e = s.getOrInitContributor(tx, pubUserID, req.Nickname, ipHash)
		if e != nil {
			return e
		}
		contrib.AccountHandleHash = hHash
		contrib.AccountMasked = maskAccountHandle(req.AccountHandle)
		contrib.EncryptedVault = vault
		// 绑定漫游账号后自动晋升为 Lv.1 常规贡献者
		if contrib.TrustLevel < model.TrustRegular {
			contrib.TrustLevel = model.TrustRegular
		}
		return tx.Save(contrib).Error
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"ok":             true,
		"public_user_id": contrib.UserID,
		"trust_level":    contrib.TrustLevel,
		"account_masked": contrib.AccountMasked,
		"message":        fmt.Sprintf("已成功绑定漫游账号 %s，信誉等级已升级为 Lv.%d！换设备输入相同账号和密码即可恢复本身份。", contrib.AccountMasked, contrib.TrustLevel),
	})
}

// POST /api/v1/identity/recover — 在新电脑/新浏览器/油猴插件中用「账号 + 恢复密码」找回原始 PrivateUserID
func (s *Server) handleIdentityRecover(c *gin.Context) {
	var req struct {
		AccountHandle string `json:"account_handle" binding:"required"`
		Passphrase    string `json:"passphrase" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写账号与恢复密码"})
		return
	}
	handleNorm := strings.ToLower(strings.TrimSpace(req.AccountHandle))
	hHash := hashAccountHandle(handleNorm)

	var contrib model.Contributor
	if err := s.db.Where("account_handle_hash = ?", hHash).First(&contrib).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "账号或恢复密码不正确"})
		return
	}
	if contrib.EncryptedVault == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该账号尚未保存漫游凭据"})
		return
	}

	privID, err := decryptPrivateID(handleNorm, req.Passphrase, contrib.EncryptedVault)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "账号或恢复密码不正确"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"ok":              true,
		"private_user_id": privID,
		"public_user_id":  contrib.UserID,
		"nickname":        contrib.Nickname,
		"trust_level":     contrib.TrustLevel,
		"reputation":      contrib.Reputation,
		"account_masked":  contrib.AccountMasked,
	})
}

func (s *Server) writeAuditLog(c *gin.Context, action, targetType, targetID, detail string) {
	actor := s.extractPublicUserID(c)
	if actor == "" {
		actor = "admin-token"
	}
	_ = s.db.Create(&model.AuditLog{
		ActorID:    actor,
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		Detail:     detail,
	}).Error
}
