package store

// countableItemCategories 是客户端按数量堆叠的物品种类。
// 钓线(11)/前导(15) 的数量字段是长度米；浮漂(28) 显式非计件。
var countableItemCategories = map[int64]bool{
	14: true, 18: true, 19: true, 20: true, 26: true, 27: true,
	29: true, 30: true, 42: true, 45: true, 46: true, 58: true,
}

// CountableItemCategories 返回计件品类的只读副本，供需要复用同一口径的包索引。
func CountableItemCategories() map[int64]bool {
	out := make(map[int64]bool, len(countableItemCategories))
	for category, countable := range countableItemCategories {
		out[category] = countable
	}
	return out
}

// IsCountableItemCategory 判断物品品类是否按数量堆叠。
func IsCountableItemCategory(category int64) bool {
	return countableItemCategories[category]
}
