package gameserver

// ---------------------------------------------------------------------------
// 容器枚举全表
// ---------------------------------------------------------------------------

// containerEnumName 将容器枚举转换为 item.container 使用的存储名。
//
//	0 背包    1/6 帐篷    2/7 汽车    3/8 船
//	4/9 摩托车   5 鱼护    10/11 房屋
//
// 未知枚举回退到背包。4/1、4/4、4/5 只对背包、鱼护、房屋和卡册等拥有
// 实际物品列表的容器返回数据；其他容器必须返回空，避免同一 GUID 被
// 客户端登记到多个容器后发生索引冲突。
func containerEnumName(v uint64) string {
	switch v {
	case 0:
		return "backpack"
	case 1, 6:
		return "tent"
	case 2, 7:
		return "car"
	case 3, 8:
		return "boat"
	case 4, 9:
		return "scooter"
	case 5:
		return "keepnet"
	case 10, 11:
		return "house"
	default:
		return "backpack"
	}
}
