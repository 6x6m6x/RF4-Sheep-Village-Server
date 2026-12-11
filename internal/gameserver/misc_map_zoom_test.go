package gameserver

// 4/10 小地图缩放持久化回归测试。
//
// 客户端把缩放档位塞进 4/10 的第三个参数（服务端原命名为 slot），
// 载体是纸地图物品（wire_class dbojlbebaca）。客户端冷启动从该物品
// wire field0(hpekgbnedon) 读回。测试覆盖：按 wire_class 动态识别、
// 每张图独立存储、clamp 边界下发、普通物品放槽兼容，以及两项边界回归：
// 非 backpack 容器的纸地图仍走放槽、缺缩放档位的上报被忽略不写库。

import (
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// zoomFieldsJSON 构造纸地图的 fields_json：field0(u32 缩放)=v，field1(guid)。
// 其余字段用 dbojlbebaca 的标准结构占位，保证 fieldIdxByCS 能定位 field0。
func zoomFieldsJSON(guid string, v uint64) string {
	f0 := `{"f":"u32","v":` + itoaU64(v) + `}`
	f1 := `{"f":"guid","g":"` + guid + `"}`
	return "[" + f0 + "," + f1 + "]"
}

func itoaU64(v uint64) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}

// seedZoomPaperMap 插入一条纸地图物品行，返回 GUID。
func seedZoomPaperMap(t *testing.T, db *store.DB, uid int64, guid string) {
	t.Helper()
	_, err := db.SQL.Exec(`
		INSERT INTO item(guid,uid,item_id,numeric_id,wire_class,type_id,container,slot,qty,fields_json,durability,workmanship)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		guid, uid, "papermap_test", 10081, paperMapWireClass, 143, "backpack", 0, 1,
		zoomFieldsJSON(guid, 0), 1.0, 1.0)
	if err != nil {
		t.Fatalf("seed 纸地图失败: %v", err)
	}
}

// runZoom4x10 构造并派发一条 4/10（纸地图缩放上报）。
func runZoom4x10(t *testing.T, srv *Server, sess *Session, guid string, scale uint32) {
	t.Helper()
	tree := proto.Args524(proto.U32(0), proto.Guid(guid), proto.U32(scale))
	ok := false
	_, ok = hItemSetSlot(&Ctx{Sess: sess, Main: 4, Sub: 10, Tree: tree, DecodeOK: true, Log: logging.Discard()})
	if !ok {
		t.Fatalf("4/10 未处理 (guid=%s)", guid[:8])
	}
}

// readField0 读回该物品 field0 的 u32 值。
func readField0(t *testing.T, db *store.DB, guid string) uint64 {
	t.Helper()
	row, err := db.GetItemByGUID(t.Context(), guid)
	if err != nil || row == nil {
		t.Fatalf("读物品失败: %v", err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil || len(fields) == 0 {
		t.Fatalf("解析 fields_json 失败: %v", err)
	}
	if fields[0].Num == nil {
		t.Fatalf("field0 无 Num")
	}
	return *fields[0].Num
}

func TestMapZoomByWireClassIndependentPerMap(t *testing.T) {
	srv, db := newDetachTestServer(t)
	uid := int64(1000001)
	sess := newProbeSess(srv)
	sess.Userid = uid

	gA := "aaaa0000000000000000000000000001"
	gB := "bbbb0000000000000000000000000002"
	seedZoomPaperMap(t, db, uid, gA)
	seedZoomPaperMap(t, db, uid, gB)

	// 两张纸地图各缩放一次，档位不同。
	runZoom4x10(t, srv, sess, gA, 210)
	runZoom4x10(t, srv, sess, gB, 230)

	if v := readField0(t, db, gA); v != 210 {
		t.Fatalf("地图A field0=%d，期望 210", v)
	}
	if v := readField0(t, db, gB); v != 230 {
		t.Fatalf("地图B field0=%d，期望 230", v)
	}
}

func TestMapZoomClamp(t *testing.T) {
	srv, db := newDetachTestServer(t)
	uid := int64(1000002)
	sess := newProbeSess(srv)
	sess.Userid = uid
	g := "cccc0000000000000000000000000003"
	seedZoomPaperMap(t, db, uid, g)

	runZoom4x10(t, srv, sess, g, 5) // < 50 → clamp 到 50
	if v := readField0(t, db, g); v != 50 {
		t.Fatalf("下界 clamp 后 field0=%d，期望 50", v)
	}
	runZoom4x10(t, srv, sess, g, 999) // > 500 → clamp 到 500
	if v := readField0(t, db, g); v != 500 {
		t.Fatalf("上界 clamp 后 field0=%d，期望 500", v)
	}
	runZoom4x10(t, srv, sess, g, 213) // 对齐 10 的倍数 → 210
	if v := readField0(t, db, g); v != 210 {
		t.Fatalf("10 倍数对齐后 field0=%d，期望 210", v)
	}
}

// TestMapZoomNonBackpackContainerKeepsSlotSemantics 覆盖审查项 P2-1：
// 纸地图在 container!=0 时是真实放槽请求，第三个参数是格位号，必须保留
// 原绑定语义，不得吞掉、也不得写成缩放 field0。
func TestMapZoomNonBackpackContainerKeepsSlotSemantics(t *testing.T) {
	srv, db := newDetachTestServer(t)
	uid := int64(1000004)
	sess := newProbeSess(srv)
	sess.Userid = uid
	g := "eeee0000000000000000000000000004"
	seedZoomPaperMap(t, db, uid, g)

	// container=1(tent)、slot=5：应是放槽，不是缩放。
	tree := proto.Args524(proto.U32(1), proto.Guid(g), proto.U32(5))
	if _, ok := hItemSetSlot(&Ctx{Sess: sess, Main: 4, Sub: 10, Tree: tree, DecodeOK: true, Log: logging.Discard()}); !ok {
		t.Fatalf("4/10 未处理")
	}

	row, err := db.GetItemByGUID(t.Context(), g)
	if err != nil || row == nil {
		t.Fatalf("读物品失败: %v", err)
	}
	if row.Container != "tent" || row.Slot != 5 {
		t.Fatalf("纸地图放槽未生效: container=%q slot=%d，期望 tent/5", row.Container, row.Slot)
	}
	if v := readField0(t, db, g); v != 0 {
		t.Fatalf("放槽不应改 field0，实际=%d", v)
	}
}

// TestMapZoomMissingScaleIgnored 覆盖审查项 P2-2（规格 US5）：
// 纸地图 4/10 只带 [container=0, guid]、缺缩放档位时必须忽略，
// 不写 item.slot、不新增 container_slot。
func TestMapZoomMissingScaleIgnored(t *testing.T) {
	srv, db := newDetachTestServer(t)
	uid := int64(1000005)
	sess := newProbeSess(srv)
	sess.Userid = uid
	g := "ffff0000000000000000000000000005"
	seedZoomPaperMap(t, db, uid, g)

	// 只有 container 与 guid，缺第三个整数。
	tree := proto.Args524(proto.U32(0), proto.Guid(g))
	if _, ok := hItemSetSlot(&Ctx{Sess: sess, Main: 4, Sub: 10, Tree: tree, DecodeOK: true, Log: logging.Discard()}); !ok {
		t.Fatalf("4/10 未处理")
	}

	row, err := db.GetItemByGUID(t.Context(), g)
	if err != nil || row == nil {
		t.Fatalf("读物品失败: %v", err)
	}
	if row.Container != "backpack" || row.Slot != 0 {
		t.Fatalf("参数不足却改了格位: container=%q slot=%d", row.Container, row.Slot)
	}
	var n int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM container_slot WHERE uid=? AND guid=?`, uid, g).Scan(&n); err != nil {
		t.Fatalf("查 container_slot 失败: %v", err)
	}
	if n != 0 {
		t.Fatalf("参数不足却新增 container_slot %d 行", n)
	}
}

func TestMapZoomDownstreamField0(t *testing.T) {
	srv, db := newDetachTestServer(t)
	uid := int64(1000003)
	sess := newProbeSess(srv)
	sess.Userid = uid
	g := "dddd0000000000000000000000000004"
	seedZoomPaperMap(t, db, uid, g)

	runZoom4x10(t, srv, sess, g, 240)
	row, err := db.GetItemByGUID(t.Context(), g)
	if err != nil || row == nil {
		t.Fatalf("读物品失败: %v", err)
	}
	tree, err := srv.ItemToTree(t.Context(), row)
	if err != nil {
		t.Fatalf("ItemToTree 失败: %v", err)
	}
	f := tree.Field(0)
	if f.Num == nil || *f.Num != 240 {
		t.Fatalf("下发 wire field0=%v，期望 240", f.Num)
	}
}
