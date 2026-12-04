package paint

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// 本文件给出全部 HTTP handler。原生侧只需 auth(paint.XxxHandler(svc)) 注册路由，
// 不需要再写任何画笔相关业务逻辑。

func handlerCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 5*time.Second)
}

// 导入整图配置可能写几百条鱼，单独放宽超时；普通读写仍走 5 秒。
func longHandlerCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 60*time.Second)
}

func writeErr(w http.ResponseWriter, err error) {
	var ae *APIError
	if errors.As(err, &ae) {
		writeJSONStatus(w, ae.Code, map[string]any{"error": ae.Msg})
		return
	}
	writeJSONStatus(w, 500, map[string]any{"error": err.Error()})
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOK(w http.ResponseWriter, v any) {
	writeJSONStatus(w, 200, v)
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	return dec.Decode(v)
}

// FishPaintListHandler GET /api/fish/paint?loc=
func FishPaintListHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		out, err := sv.ListPaint(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishPaintSaveHandler POST /api/fish/paint
func FishPaintSaveHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var p FishPaint
		if err := decode(r, &p); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.SavePaint(ctx, &p, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishPaintZoneConfigHandler POST /api/fish/paint/zone-config
// 编辑器切换「活跃区模式」或手动重掷时调用：只写模式与固定点位，立即重掷。
func FishPaintZoneConfigHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc   string           `json:"loc"`
			Items []ZoneConfigItem `json:"items"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.SaveZoneConfig(ctx, req.Loc, req.Items, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishZoneEnabledHandler POST /api/fish/paint/zone-enabled
// 单条鱼活跃区总开关；关闭后该鱼不参与任何活跃区排布。
func FishZoneEnabledHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string `json:"loc"`
			FishKey string `json:"fish_key"`
			Enabled bool   `json:"enabled"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.SetZoneEnabled(ctx, req.Loc, req.FishKey, req.Enabled, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishPaintBoostsHandler GET /api/fish/paint/boosts?loc=
// 一次性返回本水域所有鱼的倍率与来源，画笔页用它即时校验涂热点上限。
func FishPaintBoostsHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		writeOK(w, map[string]any{"rows": sv.ListBoosts(ctx, r.URL.Query().Get("loc"))})
	}
}

// FishPaintBoostGetHandler GET /api/fish/paint/boost?loc=&fish_key=
// 生态化热点区：读一条鱼当前聚团强度（含分档真源）。
func FishPaintBoostGetHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		boost, source, ok := sv.GetBoostInfo(ctx, r.URL.Query().Get("loc"), r.URL.Query().Get("fish_key"))
		writeOK(w, map[string]any{"ok": true, "boost": boost, "source": source, "found": ok})
	}
}

// FishPaintBoostHandler POST /api/fish/paint/boost
// 生态化热点区：写一条鱼的聚团强度（fish_active_boost 真源），不影响分档标签。
func FishPaintBoostHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string  `json:"loc"`
			FishKey string  `json:"fish_key"`
			Boost   float64 `json:"boost"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		actor := sv.Deps.Actor(r)
		if err := sv.SetBoost(ctx, req.Loc, req.FishKey, req.Boost, actor); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishGlobalZoneConfigGetHandler GET /api/fish/paint/global-zone-config?loc=
func FishGlobalZoneConfigGetHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		g, err := sv.GetGlobalZoneConfig(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"config": g})
	}
}

// FishGlobalZoneConfigSaveHandler POST /api/fish/paint/global-zone-config
func FishGlobalZoneConfigSaveHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var g GlobalZonePoints
		if err := decode(r, &g); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.SaveGlobalZoneConfig(ctx, &g, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishPaintDeleteHandler POST /api/fish/paint/delete
func FishPaintDeleteHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string `json:"loc"`
			FishKey string `json:"fish_key"`
		}
		if err := decode(r, &req); err != nil || req.Loc == "" || req.FishKey == "" {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.DeletePaint(ctx, req.Loc, req.FishKey, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishPaintClearHandler POST /api/fish/paint/clear
func FishPaintClearHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc string `json:"loc"`
		}
		if err := decode(r, &req); err != nil || req.Loc == "" {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.ClearPaint(ctx, req.Loc, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishWaterListHandler GET /api/fish/water?loc=
func FishWaterListHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		out, err := sv.ListWater(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishWaterSaveHandler POST /api/fish/water
func FishWaterSaveHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc   string      `json:"loc"`
			Cells []WaterCell `json:"cells"`
		}
		if err := decode(r, &req); err != nil || req.Loc == "" {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		n, trimCells, err := sv.SaveWater(ctx, req.Loc, req.Cells, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true, "cells": n, "trim_cells": trimCells})
	}
}

// FishActiveZonesHandler GET /api/fish/active-zones?loc=
func FishActiveZonesHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		out, err := sv.ListActiveZones(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishActiveZonesUpdateHandler POST /api/fish/active-zones/update
func FishActiveZonesUpdateHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req ZoneEditRequest
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.UpdateActiveZone(ctx, req, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishActiveZonesResetHandler POST /api/fish/active-zones/reset
func FishActiveZonesResetHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc string `json:"loc"`
		}
		if err := decode(r, &req); err != nil || req.Loc == "" {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.ResetActiveZones(ctx, req.Loc, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishHotspotsHandler GET /api/fish/hotspots?loc=
func FishHotspotsHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		out, err := sv.ListHotspots(ctx, r.URL.Query().Get("loc"), sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishPaintExportHandler GET /api/fish/paint/export?loc=
// 把整图鱼群配置写到 ref/fish_paint/<loc>.json，供玩家之间传递。
func FishPaintExportHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := longHandlerCtx(r)
		defer cancel()
		out, err := sv.ExportFishBundle(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishPaintImportHandler POST /api/fish/paint/import {loc,bundle}
// bundle 里的 loc 只作来源记录，实际写入目标恒为请求里的当前地图。
func FishPaintImportHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc    string     `json:"loc"`
			Bundle FishBundle `json:"bundle"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 20<<20))
		if err := dec.Decode(&req); err != nil {
			writeErr(w, bad("参数错误或文件过大（上限 20MB）"))
			return
		}
		ctx, cancel := longHandlerCtx(r)
		defer cancel()
		out, err := sv.ImportFishBundle(ctx, &req.Bundle, req.Loc, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishWaterExportHandler GET /api/fish/water/export?loc=
// 把整图水域标记写到 ref/water_paint/<loc>.json。
func FishWaterExportHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := longHandlerCtx(r)
		defer cancel()
		out, err := sv.ExportWaterBundle(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishWaterImportHandler POST /api/fish/water/import {loc,bundle}
func FishWaterImportHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc    string      `json:"loc"`
			Bundle WaterBundle `json:"bundle"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 20<<20))
		if err := dec.Decode(&req); err != nil {
			writeErr(w, bad("参数错误或文件过大（上限 20MB）"))
			return
		}
		ctx, cancel := longHandlerCtx(r)
		defer cancel()
		out, err := sv.ImportWaterBundle(ctx, &req.Bundle, req.Loc, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}
