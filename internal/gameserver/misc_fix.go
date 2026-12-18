package gameserver

// registerMiscHandlers 注册物品状态位、格位和玩家档案命令。
func registerMiscHandlers(d *Dispatch) {
	d.Register(4, 9, hItemSetFlag)
	d.Register(4, 10, hItemSetSlot)
	d.Register(3, 20, hChangeName)
	d.Register(3, 21, hChangeRegion)
	d.Register(3, 23, hVerifyEmail)
}
