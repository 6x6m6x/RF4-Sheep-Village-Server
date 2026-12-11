package admin

import (
	"net/http"
	"strconv"

	"rf4server/internal/gameserver"
	"rf4server/internal/store"
)

// handleLevelXPList GET /api/levelxp/list —— 全部等级曲线（当前生效值）。
func (s *Server) handleLevelXPList(w http.ResponseWriter, r *http.Request) {
	rows := gameserver.LevelXPConfigRows(r.Context(), s.db)
	writeJSON(w, map[string]any{
		"items":     rows,
		"max_level": len(rows) + 1,
		"total_xp":  sumLevelXP(rows),
	})
}

func sumLevelXP(rows []store.LevelXPConfig) int64 {
	var total int64
	for _, row := range rows {
		total += row.ReqXP
	}
	return total
}

// handleLevelXPSave PUT /api/levelxp/config —— 保存单级阈值。
func (s *Server) handleLevelXPSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Level int64 `json:"level"`
		ReqXP int64 `json:"req_xp"`
	}
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, "参数错误")
		return
	}
	if req.Level < 1 || req.Level > 1000 {
		httpError(w, 400, "等级需在 1~1000")
		return
	}
	if req.ReqXP < 0 || req.ReqXP > 100_000_000_000 {
		httpError(w, 400, "经验需在 0~1000亿")
		return
	}
	if err := s.db.SaveLevelXPConfig(r.Context(), req.Level, req.ReqXP, adminOf(r)); err != nil {
		httpError(w, 500, err.Error())
		return
	}
	s.db.QueuePush(r.Context(), mustJSON(map[string]any{"op": "reload_level_xp"}))
	_ = s.db.AuditLogWrite(r.Context(), adminOf(r), "level_xp_save",
		strconv.FormatInt(req.Level, 10), strconv.FormatInt(req.ReqXP, 10))
	writeJSON(w, map[string]any{"ok": true, "queued": true})
}

// handleLevelXPReset DELETE /api/levelxp/config?level=N —— 删除该级覆盖，恢复内置默认。
func (s *Server) handleLevelXPReset(w http.ResponseWriter, r *http.Request) {
	level, err := strconv.ParseInt(r.URL.Query().Get("level"), 10, 64)
	if err != nil || level < 1 {
		httpError(w, 400, "缺少有效 level")
		return
	}
	if err := s.db.DeleteLevelXPConfig(r.Context(), level); err != nil {
		httpError(w, 500, err.Error())
		return
	}
	s.db.QueuePush(r.Context(), mustJSON(map[string]any{"op": "reload_level_xp"}))
	_ = s.db.AuditLogWrite(r.Context(), adminOf(r), "level_xp_reset", strconv.FormatInt(level, 10), "")
	writeJSON(w, map[string]any{"ok": true, "queued": true})
}
