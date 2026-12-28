package api

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

// 查询失败时不缓存不完整结果，日志只记录路由和错误，避免向客户端暴露 SQL 细节。
func queryFailed(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	log.Printf("[query] %s: %v", c.FullPath(), err)
	setPrivateNoStore(c)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "数据读取失败，请稍后重试"})
	return true
}
