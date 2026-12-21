package gameserver

// 供养人 1~12 级（300-311）：「使用第 N 级成分制作诱饵」。
//
// 分级依据：静态库 item_def.attrs_json.eomaojpappj 是 IEEE754 float 编码的
// 窝料制作技能解锁百分比（skill%），与官方 Wiki「Making groundbait」的
// アンロック一覧（1-13 级解锁表）逐项吻合。游戏把窝料成分分成三类，各有
// 自己的物品前缀，但共用同一套 skill% 分级：
//
//	混合物(mix_*) / 添加剂(feedadds_*) / 增香剂(aroma_*) / 煮饵(crushed_boils)
//
// 成就的 1~12 级对应 12 个 skill% 档位（第 13 档 100% 超出成就范围，不计）：
//
//	级1=0%  级2=15% 级3=30% 级4=40% 级5=50% 级6=60%
//	级7=70% 级8=75% 级9=80% 级10=85% 级11=90% 级12=95%
//
// 实机校验（玩家反馈）：
//   - 泥土 Clay(skill50%, 添加剂) → 第 5 级 → 304
//   - 亚麻籽 mix_flaxseed(skill90%, 混合物) → 第 11 级 → 310
//
// 注意区分：亚麻籽有三样不同的东西，等级各不相同——
//   - mix_flaxseed     亚麻籽（混合物）90% → 第11级
//   - feedadds_linseed 亚麻籽（添加剂）70% → 第7级
//   - aroma_linseedoil 亚麻油（增香剂）85% → 第10级
//
// 另：dlmaaeecbci 是玩家等级要求、icjbboidfga 的 hvz_base/sup_N 是物品排序
// 编号，二者都不是成分等级，旧实现误用它们导致大面积错判。
//
// 判定：9/1 制作窝料成功时，用本次真实扣掉的原料（usedMats）查成分等级，
// 命中哪一档就点亮 299+tier。三类成分都算，不局限某一个槽。

// feedMaterialTier 窝料成分 item_id → 成分等级（1..12）。
// 由静态库 eomaojpappj(skill%) 生成，覆盖混合物 mix_*、添加剂 feedadds_*、
// 增香剂 aroma_* 三类及打碎的煮饵；不含 box_mix_* 盒装（同物品的包装）。
var feedMaterialTier = map[string]int64{
	// 第1级 (skill=0%)
	"aroma_vanila":            1, // 香子兰（增香剂）
	"aroma_caramel":           1, // 焦糖（增香剂）
	"aroma_sunoil":            1, // 葵花油（增香剂）
	"mix_semolina":            1, // 碎麦米（混合物）
	"mix_groundcrackers":      1, // 磨碎的饼干（混合物）
	"feedadds_flymaggots":     1, // 蛆虫（添加剂）
	"feedadds_bloodworms":     1, // 红虫（添加剂）
	"feedadds_corn":           1, // 玉米（添加剂）
	"feedadds_milletporridge": 1, // 煮的小米（添加剂）
	// 第2级 (skill=15%)
	"aroma_fishoil":   2, // 鱼肝油（增香剂）
	"mix_pearlbarley": 2, // 磨碎的珍珠麦（混合物）
	"mix_combi":       2, // 混合饲料（混合物）
	"aroma_creme":     2, // 奶油（增香剂）
	// 第3级 (skill=30%)
	"aroma_aniseoil":   3, // 茴香油（增香剂）
	"aroma_garlic":     3, // 大蒜（增香剂）
	"mix_oatflakes":    3, // 燕麦片（混合物）
	"feedadds_peas":    3, // 豌豆（添加剂）
	"feedadds_cookies": 3, // 磨碎的饼干（添加剂）
	// 第4级 (skill=40%)
	"aroma_fennel":          4, // 莳萝（增香剂）
	"mix_groundpeas":        4, // 磨碎的豌豆（混合物）
	"feedadds_choppedworms": 4, // 切碎的蠕虫（添加剂）
	"aroma_banana":          4, // 香蕉（增香剂）
	// 第5级 (skill=50%)
	"aroma_canabis":        5, // 大麻籽油（增香剂）
	"mix_cornflour":        5, // 磨碎的玉米（混合物）
	"feedadds_clay":        5, // 泥土（添加剂）——实机校验：第5级
	"feedadds_breadcrumbs": 5, // 面包糠（添加剂）
	"aroma_mint":           5, // 薄荷（增香剂）
	// 第6级 (skill=60%)
	"aroma_honey":          6, // 蜂蜜（增香剂）
	"mix_hempyflour":       6, // 大麻籽（混合物）
	"feedadds_pelets":      6, // 颗粒（添加剂）
	"feedadds_pumpkinseed": 6, // 南瓜子（添加剂）
	"aroma_whitechoc":      6, // 白巧克力（增香剂）
	// 第7级 (skill=70%)
	"aroma_coriander":   7, // 芫荽（增香剂）
	"mix_sunflowerseed": 7, // 葵花子（混合物）
	"feedadds_casters":  7, // 蛆虫蛹（添加剂）
	"feedadds_linseed":  7, // 亚麻籽（添加剂）——注意与 mix_flaxseed 不同
	"aroma_cocos":       7, // 椰子果（增香剂）
	// 第8级 (skill=75%)
	"crushed_boils": 8, // 打碎的煮饵（煮饵类）
	// 第9级 (skill=80%)
	"aroma_blackpapper": 9, // 黑胡椒（增香剂）
	"mix_wheatbran":     9, // 麦皮（混合物）
	"feedadds_biscuit":  9, // 蛋糕（添加剂）
	"mix_ryebran":       9, // 黑麦麸皮（混合物）
	"aroma_redplum":     9, // 红梅（增香剂）
	"feedadds_bormash":  9, // 钩虾（添加剂）
	// 第10级 (skill=85%)
	"aroma_linseedoil": 10, // 亚麻油（增香剂）——注意与 mix_flaxseed 不同
	"aroma_cinnamon":   10, // 桂皮（增香剂）
	"aroma_apricot":    10, // 杏子（增香剂）
	// 第11级 (skill=90%)
	"aroma_salmon":          11, // 鲑鱼（增香剂）
	"mix_flaxseed":          11, // 亚麻籽（混合物）——实机校验：第11级
	"feedadds_zebramussels": 11, // 斑马纹贻贝（添加剂）
	"mix_rapsseed":          11, // 油菜籽（混合物）
	"feedadds_nutmix":       11, // 混合坚果（添加剂）
	"aroma_crawfish":        11, // 河螯虾（增香剂）
	// 第12级 (skill=95%)
	"aroma_crabmussels":  12, // 螃蟹和贻贝（增香剂）
	"aroma_bitteralmond": 12, // 苦杏仁（增香剂）
	"aroma_squid":        12, // 鱿鱼（增香剂）
}

// feedTiersOfMaterials 从本次用料里取出命中的成分等级集合。
// 混合物(mix_*)、添加剂(feedadds_*)、增香剂(aroma_*)、煮饵都算——
// 用户口径是「都算」，不局限某一个槽，但要按物品真实类别区分等级。
func feedTiersOfMaterials(mats []string) map[int64]bool {
	out := map[int64]bool{}
	for _, id := range mats {
		if t, ok := feedMaterialTier[id]; ok {
			out[t] = true
		}
	}
	return out
}

// feedTierIs 供养人第 n 级：本次用料里出现第 n 级成分。
func feedTierIs(n int64) func(achievementEvent) bool {
	return func(ev achievementEvent) bool { return ev.FeedTiers[n] }
}
