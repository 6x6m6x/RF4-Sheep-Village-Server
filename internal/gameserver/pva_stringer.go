package gameserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// PVA 水溶网是整件串饵（3103），与填充干混合的 PVA 棒（145）分开。
// 颗数由产物规格决定，每次制作一串，在背包中占一件。
const catPVAStringer = 61

func pvaStringerCount(itemID string) int64 {
	switch itemID {
	case "pvas_b5", "pvas_p5":
		return 5
	case "pvas_b10", "pvas_p10":
		return 10
	case "pvas_b15", "pvas_p15":
		return 15
	case "pvas_b25", "pvas_p25":
		return 25
	}
	return 0
}

func pvaStringerAccepts(output, bait string) bool {
	return strings.HasPrefix(output, "pvas_b") && isBoilItemID(bait) ||
		strings.HasPrefix(output, "pvas_p") && strings.HasPrefix(bait, "plt_")
}

// 客户端 alcjeabnpbb.eahgjdpofgm 用 3103.f1 查钓饵定义，再按 f2 构建串饵。
// 空型号会让它取不到饵模型，即使竿 f5 和钩 GUID 均有效也不能正常抛投。
func setPVAStringer(fields []proto.Field, bait *store.ItemDef, count int64) float64 {
	if len(fields) < 3 || bait == nil || bait.Category != catBait || count <= 0 {
		return 0
	}
	grams := float32(itemDefCastWeightG(bait) * float64(count))
	if !(grams > 0) || math.IsInf(float64(grams), 0) {
		return 0
	}
	fields[0] = proto.FNum("U32", uint64(proto.F32Bits(grams)))
	fields[1] = proto.FStr("U32N", proto.S(bait.ItemID))
	fields[2] = proto.FNum("U32", uint64(count))
	return float64(grams)
}

// 静态配方只列出 hvz_pva_string，选中的钓饵在 9/1 的材料槽中。
// 先在同一事务内处理钓饵，水溶线和贩卖机扣款仍由原有流程处理。
func (r *craftRun) preparePVAStringerTx(tx *sql.Tx) error {
	count := pvaStringerCount(r.outputID)
	var selected *store.Item
	var baitID string
	for _, slot := range r.req.Materials {
		if slot.ItemID == "craft_feed_pva_material" {
			continue
		}
		id := slot.Species
		var row *store.Item
		if !r.isVendCraft {
			var err error
			row, err = r.srv.DB.GetItemByGUIDTx(r.cctx, tx, slot.GUID)
			if err != nil || row == nil || row.UID != r.uid || row.Container != "backpack" || row.RigGUID != "" {
				return errors.New("选中材料不可用")
			}
			if id != "" && id != row.ItemID {
				return errors.New("材料与选中实例不符")
			}
			id = row.ItemID
		}
		if id == "hvz_pva_string" {
			continue
		}
		if baitID != "" || !pvaStringerAccepts(r.outputID, id) {
			return errors.New("饵料与水溶网规格不符")
		}
		baitID, selected = id, row
	}
	if baitID == "" || count == 0 {
		return errors.New("缺少饵料或规格无效")
	}
	def, err := itemDefByItemIDTx(r.cctx, tx, baitID)
	if err != nil {
		return err
	}
	fields, err := FieldsFromJSON(r.producedRow.FieldsJSON)
	if err != nil || setPVAStringer(fields, def, count) == 0 {
		return errors.New("无法生成串饵模型")
	}
	r.producedRow.FieldsJSON, err = FieldsToJSON(fields)
	if err != nil {
		return err
	}
	if selected != nil {
		got, err := consumeItemQtyTx(r.cctx, tx, selected, count)
		if err != nil {
			return err
		}
		if got != count {
			return fmt.Errorf("选中的钓饵不足 %d 颗", count)
		}
		r.touched = append(r.touched, selected.GUID)
	}
	return nil
}

// 旧成品可能只存了线，未记录当时选的饵。缺失时仅为本次下发和抛重
// 选取同类有效模型，不向旧档写入推测的配方，也不追扣库存。
func (s *Server) projectPVAStringer(ctx context.Context, itemID string, fields []proto.Field) float64 {
	count := pvaStringerCount(itemID)
	if count == 0 || len(fields) < 3 {
		return 0
	}
	baitID := fields[1].StrOr()
	if pvaStringerAccepts(itemID, baitID) {
		grams := float64(math.Float32frombits(fields[0].U32()))
		if fields[2].U32() == uint32(count) && grams > 0 && !math.IsInf(grams, 0) {
			return grams
		}
	} else if strings.HasPrefix(itemID, "pvas_b") {
		baitID = "boils_cb_bg10"
	} else {
		baitID = "plt_cb_cvr14"
	}
	def, err := s.DB.GetItemDefByItemID(ctx, baitID)
	if err != nil {
		return 0
	}
	return setPVAStringer(fields, def, count)
}
