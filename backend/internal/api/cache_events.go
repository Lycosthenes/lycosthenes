package api

import (
	"context"

	"biliup-clip/backend/internal/service"
)

// 使用稳定的数据库键，不把 Go 枚举值写入共享数据库。
var changeScopes = map[cacheInvalidationScope]service.Change{
	cacheScopeSessions:      service.SessionsChanged,
	cacheScopeAIStatus:      service.AIStatusChanged,
	cacheScopeDrafts:        service.DraftsChanged,
	cacheScopeGames:         service.GamesChanged,
	cacheScopeSiteInfo:      "site_info",
	cacheScopeIdentity:      "identity",
	cacheScopeFeedback:      "feedback",
	cacheScopeCollabRequest: "collaboration",
	cacheScopeGameCatalog:   "catalog",
	cacheScopeAll:           "all",
}

func (s *Server) recordHTTPChange(scope cacheInvalidationScope) {
	if kind, ok := changeScopes[scope]; ok {
		s.changes.Record(kind)
	}
}

func (s *Server) onChange(kind service.Change) {
	for scope, event := range changeScopes {
		if event == kind {
			s.invalidateScope(scope)
			return
		}
	}
}

func (s *Server) WatchChanges(ctx context.Context) <-chan struct{} {
	return s.changes.Watch(ctx)
}
