package httpapi

import (
	"context"
	"net/http"

	"croon/server/internal/auth"
)

// allowedSourceIDs 返回当前用户被允许访问的媒体源。
// restricted 为 false 表示不限制（管理员，或权限列表为空）。
func (s *Server) allowedSourceIDs(ctx context.Context, p auth.Principal) (ids []int64, restricted bool, err error) {
	if p.Admin {
		return nil, false, nil
	}

	list, err := s.members.AllowedSources(ctx, p.MemberID)
	if err != nil {
		return nil, true, err
	}
	if len(list) == 0 {
		return nil, false, nil // 未配置 = 不限制
	}
	return list, true, nil
}

func (s *Server) canAccessSource(ctx context.Context, p auth.Principal, sourceID int64) bool {
	ids, restricted, err := s.allowedSourceIDs(ctx, p)
	if err != nil {
		return false
	}
	if !restricted {
		return true
	}
	for _, id := range ids {
		if id == sourceID {
			return true
		}
	}
	return false
}

func (s *Server) canAccessWork(ctx context.Context, p auth.Principal, workID int64) bool {
	ids, restricted, err := s.allowedSourceIDs(ctx, p)
	if err != nil || !restricted {
		return err == nil
	}

	sourceID, err := s.catalog.WorkSourceID(ctx, workID)
	if err != nil {
		return false
	}
	for _, id := range ids {
		if id == sourceID {
			return true
		}
	}
	return false
}

// historySummary 是「我的历史」页顶部的汇总卡片。
func (s *Server) historySummary(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())

	contentType, ok := contentTypeParam(w, r)
	if !ok {
		return
	}

	ids, restricted, err := s.allowedSourceIDs(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not load permissions")
		return
	}
	var filter []int64
	if restricted {
		filter = ids
	}

	summary, err := s.catalog.HistorySummary(r.Context(), p.MemberID, filter, contentType)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "could not compute history summary")
		return
	}
	writeJSON(w, http.StatusOK, summary)
}
