package api

import (
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// 查询失败时不缓存不完整结果，日志只记录路由和错误，避免向客户端暴露 SQL 细节。
func queryFailed(c *gin.Context, err error) bool {
	return storageFailed(c, err, "数据读取失败，请稍后重试")
}

func writeFailed(c *gin.Context, err error) bool {
	return storageFailed(c, err, "数据保存失败，请稍后重试")
}

func storageFailed(c *gin.Context, err error, message string) bool {
	if err == nil {
		return false
	}
	log.Printf("[storage] %s %s: %v", c.Request.Method, c.FullPath(), err)
	setPrivateNoStore(c)
	c.JSON(http.StatusInternalServerError, gin.H{"error": message})
	return true
}

// recordFailed 保留明确的 404，数据库故障不能冒充记录不存在。
func recordFailed(c *gin.Context, err error, message string) bool {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": message})
		return true
	}
	return queryFailed(c, err)
}
