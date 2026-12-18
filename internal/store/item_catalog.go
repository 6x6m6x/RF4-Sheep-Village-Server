package store

import (
	"context"
	"database/sql"
)

// ItemQuery 只能通过调用方提供的连接查询。事务内另开连接既看不到未提交的来源，
// 也可能在单连接玩家库中等待自己释放连接。
type ItemQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// ItemCatalog 为当前玩家补充静态库没有的定义。查无定义返回 sql.ErrNoRows。
// ForItem 应按实例来源解析，不能假定存档编号仍指向当前目录中的同一物品。
// 读取其他玩家实例时 owner 为 0，此时只允许读原始定义，不映射活动目录。
// 批量查询每批最多 500 个缺失编号。列表只返回本目录新增的定义。
type ItemCatalog interface {
	ByNumericID(ctx context.Context, q ItemQuery, owner, numericID int64) (*ItemDef, error)
	ByItemID(ctx context.Context, q ItemQuery, owner int64, itemID string) (*ItemDef, error)
	ForItem(ctx context.Context, q ItemQuery, owner int64, item *Item) (*ItemDef, error)
	Categories(ctx context.Context, q ItemQuery, owner int64, missing []int64) (map[int64]int64, error)
	ListByCategory(ctx context.Context, q ItemQuery, owner, category int64) ([]*ItemDef, error)
}

// ItemOrigin 随定义传给待创建实例，不进入物品快照。实现需可比较，不能携带连接或可变会话状态。
// Record 与物品行共用事务，不得自行提交。CanMerge 只筛选上游已限定的候选堆。
type ItemOrigin interface {
	Record(ctx context.Context, tx SQLExecer, guid, itemID string) error
	CanMerge(ctx context.Context, q ItemQuery, guid string) (bool, error)
}

type itemCatalogKey struct{}
type itemCatalogScope struct {
	owner   int64
	catalog ItemCatalog
}

// WithItemCatalog 仅为此次操作绑定可信的本地目录。非正玩家号或 nil 目录清除继承的绑定。
func WithItemCatalog(ctx context.Context, owner int64, catalog ItemCatalog) context.Context {
	var scope itemCatalogScope
	if owner > 0 && catalog != nil {
		scope = itemCatalogScope{owner, catalog}
	}
	return context.WithValue(ctx, itemCatalogKey{}, scope)
}

func catalogScope(ctx context.Context) itemCatalogScope {
	scope, _ := ctx.Value(itemCatalogKey{}).(itemCatalogScope)
	return scope
}

// ItemCatalogOwner 返回本次操作的目录所有者。原版上下文返回 0。
func ItemCatalogOwner(ctx context.Context) int64 { return catalogScope(ctx).owner }

const itemDefSelect = `SELECT numeric_id, COALESCE(item_id,''), COALESCE(category,0), COALESCE(kind,''),
	COALESCE(brand,''), COALESCE(attrs_json,'') FROM item_def `

func scanItemDef(row interface{ Scan(...any) error }) (*ItemDef, error) {
	def := &ItemDef{}
	if err := row.Scan(&def.NumericID, &def.ItemID, &def.Category, &def.Kind, &def.Brand, &def.AttrsJSON); err != nil {
		return nil, err
	}
	return def, nil
}

// LookupItemDef 和 LookupItemDefByItemID 同时供 DB 和已有事务使用。
func LookupItemDef(ctx context.Context, q ItemQuery, numericID int64) (*ItemDef, error) {
	def, err := scanItemDef(q.QueryRowContext(ctx, itemDefSelect+"WHERE numeric_id=?", numericID))
	if err == sql.ErrNoRows {
		if scope := catalogScope(ctx); scope.catalog != nil {
			return scope.catalog.ByNumericID(ctx, q, scope.owner, numericID)
		}
	}
	return def, err
}

func LookupItemDefByItemID(ctx context.Context, q ItemQuery, itemID string) (*ItemDef, error) {
	def, err := scanItemDef(q.QueryRowContext(ctx, itemDefSelect+"WHERE item_id=?", itemID))
	if err == sql.ErrNoRows {
		if scope := catalogScope(ctx); scope.catalog != nil {
			return scope.catalog.ByItemID(ctx, q, scope.owner, itemID)
		}
	}
	return def, err
}

// LookupItemDefForItem 保持原版按编号读静态定义。静态未命中时优先取创建时的来源，
// 跳过活动目录的数字编号查询，避免客户端重新分配编号后把旧实例认作另一件物品。
func LookupItemDefForItem(ctx context.Context, q ItemQuery, it *Item) (*ItemDef, error) {
	if it == nil {
		return nil, sql.ErrNoRows
	}
	def, err := scanItemDef(q.QueryRowContext(ctx, itemDefSelect+"WHERE numeric_id=?", it.NumericID))
	if err != sql.ErrNoRows {
		return def, err
	}
	scope := catalogScope(ctx)
	if scope.catalog == nil {
		return nil, err
	}
	if it.UID != scope.owner {
		scope.owner = 0
	}
	return scope.catalog.ForItem(ctx, q, scope.owner, it)
}

func (d *DB) GetItemDefForItem(ctx context.Context, it *Item) (*ItemDef, error) {
	return LookupItemDefForItem(ctx, d.SQL, it)
}

// InheritItemOriginTx 在来源行被扣减或删除前解析子件的来源。原版不增加任何查询。
func InheritItemOriginTx(ctx context.Context, tx *sql.Tx, src, child *Item) error {
	if catalogScope(ctx).catalog == nil {
		return nil
	}
	def, err := LookupItemDefForItem(ctx, tx, src)
	if err != nil {
		return err
	}
	child.Origin = def.Origin
	return nil
}
