package gameserver

// 每个渔获键独立调校。列依次为开场方式，横切、翻滚、持续下潜、游动与回游、
// 水面动作的权重，持续下潜秒数上限，特征游速。剩余水下权重留给原池下潜。
// 这些是模拟器的玩法参数，水面动作另受客户端水况限制，不是实测概率。
var speciesFightPlans = map[string]fightPlan{
	// 鲤鱼、锦鲤和大型草食鱼。回游后转向，底层持续拉扯。
	"carp":          {diveStart, 19, 7, 32, 17, 10, 4.2, 1.15},  // 普通鲤鱼
	"carp_albino":   {dashStart, 21, 8, 28, 18, 12, 3.8, 1.12},  // 鳞鲤(白化)
	"carp_ghost":    {diveStart, 17, 10, 35, 14, 9, 4.5, 1.08},  // 鳞鲤(人面鲤)
	"carp_red":      {dashStart, 24, 8, 26, 18, 14, 3.4, 1.24},  // 匈红鲤(鳞鲤)
	"common_carp":   {dashStart, 23, 6, 30, 16, 11, 4.4, 1.26},  // 三花鲤鱼
	"m_carp":        {diveStart, 16, 9, 36, 15, 8, 4.7, 1.08},   // 镜鲤
	"m_carp_albino": {diveStart, 18, 10, 33, 14, 10, 4.2, 1.04}, // 镜鲤(白化)
	"m_carp_ghost":  {rollStart, 15, 12, 34, 14, 7, 4.9, 1.02},  // 镜鲤(人面鲤)
	"m_carp_red":    {dashStart, 21, 9, 31, 16, 12, 4.1, 1.21},  // 匈红鲤(镜鲤)
	"l_carp":        {dashStart, 21, 7, 32, 18, 10, 4.6, 1.19},  // 带形镜鲤
	"l_carp_albino": {diveStart, 19, 9, 34, 15, 11, 4.3, 1.14},  // 带形镜鲤(白化)
	"l_carp_ghost":  {rollStart, 17, 12, 33, 14, 8, 4.8, 1.11},  // 带形镜鲤(人面鲤)
	"n_carp":        {diveStart, 15, 8, 40, 13, 7, 5.0, 1.03},   // 无鳞鲤
	"n_carp_albino": {diveStart, 17, 10, 37, 14, 9, 4.6, 1.07},  // 无鳞鲤(白化)
	"n_carp_ghost":  {rollStart, 14, 13, 38, 12, 6, 5.2, 0.99},  // 无鳞鲤 (人面鲤)
	"r_carp":        {dashStart, 22, 8, 30, 18, 11, 4.0, 1.16},  // 框形镜鲤
	"r_carp_albino": {diveStart, 20, 10, 32, 15, 12, 4.3, 1.1},  // 框形镜鲤(白化)
	"r_carp_ghost":  {diveStart, 18, 11, 35, 14, 8, 4.7, 1.06},  // 框形镜鲤(人面鲤)
	"din_l_carp":    {dashStart, 23, 9, 31, 18, 12, 4.9, 1.28},  // 丁克斯带形鲤
	"din_m_carp":    {diveStart, 19, 10, 38, 14, 9, 5.3, 1.17},  // 丁克斯镜鲤
	"din_n_carp":    {diveStart, 16, 11, 42, 12, 7, 5.6, 1.12},  // 丁克斯无鳞鲤
	"s_freaks":      {rollStart, 20, 16, 34, 13, 15, 5.4, 1.26}, // C2超级怪胎
	"g_carp":        {dashStart, 29, 6, 25, 21, 15, 4.3, 1.53},  // 草鱼
	"g_carp_albino": {dashStart, 27, 8, 28, 19, 14, 4.6, 1.47},  // 白化草鱼
	"b_carp":        {diveStart, 15, 7, 43, 15, 5, 5.5, 1.12},   // 黑鲩
	"bh_carp":       {diveStart, 17, 6, 39, 18, 9, 5.1, 1.08},   // 鳙鱼
	"s_carp":        {dashStart, 27, 10, 24, 16, 21, 3.8, 1.42}, // 鲢鱼
	"midori_g":      {dashStart, 20, 8, 29, 19, 14, 4.0, 1.18},  // 绿鲤
	"hi_utsri":      {dashStart, 23, 10, 25, 16, 16, 3.6, 1.24}, // 绯写锦鲤
	"kohaku":        {diveStart, 19, 8, 31, 17, 14, 4.1, 1.14},  // 红白锦鲤
	"m_goshiki":     {rollStart, 20, 13, 27, 15, 13, 3.9, 1.18}, // 圆点五色锦鲤
	"n_asagi":       {dashStart, 24, 6, 27, 19, 11, 3.7, 1.31},  // 鸣海浅黄锦鲤
	"o_ogon":        {diveStart, 18, 9, 33, 16, 12, 4.4, 1.11},  // 橙黄金锦鲤
	"yotsushiro":    {dashStart, 21, 11, 26, 18, 15, 3.8, 1.22}, // 四白锦鲤
	"bl_buffalo":    {diveStart, 14, 8, 39, 15, 5, 4.9, 0.98},   // 黑牛胭脂鱼
	"buffalo":       {diveStart, 17, 7, 36, 18, 6, 4.5, 1.06},   // 大口水牛鱼
	"alb_barbel":    {dashStart, 23, 8, 30, 14, 6, 3.8, 1.28},   // 白化鲃鱼
	"c_barbel":      {diveStart, 20, 7, 34, 15, 5, 4.2, 1.24},   // 常见鲃鱼
	"sh_barbel":     {dashStart, 25, 7, 32, 13, 7, 4.1, 1.37},   // 短头梭鲃
	"chukuchan":     {diveStart, 14, 8, 34, 18, 4, 2.8, 0.79},   // 亚口鱼
	"fwdrum":        {rollStart, 17, 15, 33, 13, 6, 4.1, 1.12},  // 淡水石首鱼

	// 鲫、鳊、丁鱥。小幅横摆和回游，保留短潜。
	"crucian":    {freeStart, 14, 8, 18, 28, 10, 2.2, 0.72}, // 银鲫
	"c.carp":     {diveStart, 13, 9, 24, 21, 8, 2.5, 0.8},   // 金鲫
	"karasekarp": {dashStart, 17, 8, 26, 19, 11, 2.8, 0.91}, // 鲤鲫
	"bream":      {diveStart, 13, 10, 28, 19, 9, 3.1, 0.81}, // 欧鳊
	"b_bream":    {freeStart, 15, 9, 18, 23, 10, 1.9, 0.69}, // 上口欧鳊
	"e_bream":    {diveStart, 16, 8, 27, 18, 7, 3.3, 0.86},  // 东方欧鳊
	"wa_bream":   {freeStart, 16, 10, 17, 21, 9, 1.8, 0.73}, // 白眼欧鳊
	"s.bream":    {freeStart, 13, 8, 16, 24, 11, 1.7, 0.65}, // 银鲷鱼
	"v_bream":    {dashStart, 19, 7, 19, 21, 12, 2.2, 0.89}, // 文鳊
	"tench":      {diveStart, 12, 12, 36, 14, 4, 3.7, 0.77}, // 丁鱥
	"g_tench":    {rollStart, 14, 14, 33, 14, 6, 3.4, 0.82}, // 金丁鱥
	"kw_tench":   {diveStart, 13, 11, 39, 13, 5, 4.0, 0.8},  // 库尔斯多夫丁鱥
	"c_nase":     {diveStart, 18, 6, 24, 19, 5, 2.6, 0.94},  // 大鼻软口鱼

	// 伏击型鱼、鲈鱼和雀鳝。刺中横切，水面短促甩头。
	"n.pike":        {dashStart, 21, 8, 7, 7, 40, 3.1, 1.57},    // 常见狗鱼
	"perch":         {dashStart, 25, 11, 13, 12, 17, 2.0, 1.24}, // 鲈鱼
	"e.pikeperch":   {diveStart, 19, 10, 29, 14, 6, 3.5, 1.22},  // 梭鲈鱼
	"zander":        {diveStart, 21, 8, 32, 12, 5, 3.8, 1.28},   // 梭鲈（兼容旧键）
	"walleye":       {dashStart, 24, 9, 23, 16, 9, 3.0, 1.31},   // 玻璃梭鲈
	"barsch":        {diveStart, 18, 9, 26, 13, 7, 2.4, 1.04},   // 俄罗斯梭吻鲈
	"ruffe":         {rollStart, 14, 14, 20, 14, 4, 1.5, 0.68},  // 梅花鲈
	"ruffe_n":       {diveStart, 16, 11, 22, 13, 5, 1.7, 0.73},  // 长吻梅花鲈
	"a.sleeper":     {rollStart, 13, 16, 23, 13, 6, 1.5, 0.63},  // 葛氏鲈塘鳢
	"asp":           {dashStart, 35, 6, 12, 20, 20, 3.2, 1.76},  // 赤梢鱼
	"chan_m":        {dashStart, 31, 7, 14, 18, 17, 2.6, 1.53},  // 蒙古红鲌
	"agar":          {diveStart, 19, 18, 30, 11, 16, 4.7, 1.31}, // 鳄雀鳝
	"sgar":          {rollStart, 24, 17, 16, 15, 19, 2.8, 1.28}, // 斑点雀鳝
	"lm_b_bass":     {dashStart, 29, 14, 14, 12, 33, 2.9, 1.42}, // 大口黑鲈
	"sm_bass":       {rollStart, 32, 15, 10, 13, 36, 2.5, 1.56}, // 小口黑鲈
	"sp_bass":       {dashStart, 30, 12, 15, 14, 29, 2.7, 1.51}, // 斑点黑鲈
	"hs_bass":       {dashStart, 33, 9, 17, 15, 22, 3.3, 1.66},  // 杂交条纹狼鲈
	"s_bass":        {dashStart, 35, 7, 19, 17, 20, 4.2, 1.82},  // 条纹狼鲈
	"wh_bass":       {dashStart, 28, 10, 14, 18, 19, 2.3, 1.4},  // 金眼狼鲈
	"bp_bass":       {rollStart, 27, 16, 15, 12, 26, 2.8, 1.39}, // 眼点丽鱼
	"b_gill":        {dashStart, 22, 13, 13, 17, 15, 1.8, 1.08}, // 蓝鳃太阳鱼
	"black_crappie": {dashStart, 23, 12, 14, 19, 18, 2.1, 1.12}, // 黑斑刺盖太阳鱼
	"white_crappie": {freeStart, 25, 10, 12, 21, 16, 2.0, 1.15}, // 白刺盖太阳鱼
	"pumps_sunfish": {rollStart, 19, 14, 12, 18, 13, 1.6, 0.96}, // 驼背太阳鱼
	"resfish":       {diveStart, 20, 12, 19, 16, 11, 2.2, 1.01}, // 小冠太阳鱼
	"warm":          {dashStart, 24, 11, 10, 17, 16, 1.7, 1.07}, // 太阳鱼

	// 鲑、鳟、红点鲑与茴鱼。横向折返，深水型保留更长的抗拉段。
	"a_salmon":         {dashStart, 33, 9, 18, 16, 26, 4.8, 1.88},  // 大西洋鲑
	"k_salmon":         {dashStart, 31, 8, 22, 17, 23, 4.6, 1.79},  // 里海鲑鱼
	"l_salmon":         {dashStart, 29, 11, 19, 18, 24, 4.1, 1.72}, // 拉多加鲑
	"bs_salmon":        {dashStart, 30, 12, 17, 18, 25, 3.9, 1.68}, // 隆头鳟
	"taimen":           {dashStart, 26, 13, 24, 13, 25, 5.0, 1.8},  // 哲罗鱼
	"chavycha":         {diveStart, 28, 10, 27, 15, 22, 5.4, 1.91}, // 大鳞麻哈鱼
	"keta":             {dashStart, 32, 10, 16, 17, 23, 3.8, 1.75}, // 大麻哈鱼
	"kijuch":           {dashStart, 35, 11, 12, 16, 28, 3.4, 1.84}, // 银鳟鱼
	"gorbusha":         {dashStart, 31, 13, 12, 18, 24, 2.9, 1.62}, // 粉鲑
	"nerka":            {rollStart, 33, 14, 12, 14, 27, 3.1, 1.69}, // 红大麻哈鱼
	"onkor_m":          {dashStart, 31, 11, 17, 16, 22, 3.5, 1.65}, // 马苏鱼
	"onkor_mg":         {rollStart, 29, 14, 15, 16, 25, 3.2, 1.64}, // 马苏大麻哈鱼
	"riv_brown_trout":  {dashStart, 27, 12, 19, 14, 24, 2.8, 1.52}, // 鳟鱼
	"riv_rb_trout":     {dashStart, 33, 13, 13, 15, 27, 3.3, 1.74}, // 虹鳟
	"mikija":           {rollStart, 32, 15, 14, 12, 29, 3.5, 1.78}, // 堪察加虹鳟
	"sevan_trout":      {dashStart, 28, 10, 22, 15, 19, 3.9, 1.57}, // 塞凡湖鳟
	"gc_smelt":         {diveStart, 21, 9, 33, 14, 10, 4.4, 1.32},  // 湖鳟鱼
	"a_char":           {diveStart, 12, 5, 22, 5, 14, 5.0, 1.12},   // 北极红点鲑
	"chartus_kuoriius": {diveStart, 13, 4, 21, 5, 12, 5.5, 1.17},   // 廓里湖红点鲑
	"dr_char":          {rollStart, 22, 12, 27, 13, 16, 3.6, 1.36}, // 黄斑红点鲑
	"kunja":            {diveStart, 23, 10, 26, 15, 17, 4.2, 1.43}, // 白斑红点鲑
	"malma":            {dashStart, 25, 11, 21, 14, 20, 3.5, 1.47}, // 花羔红点斑鲑
	"neiva":            {dashStart, 24, 12, 17, 17, 18, 2.4, 1.26}, // 内维红点鲑
	"salvel_l":         {dashStart, 26, 13, 17, 15, 23, 3.0, 1.48}, // 美洲红点鲑
	"golets_lev":       {diveStart, 19, 10, 26, 14, 12, 2.6, 1.18}, // 莱文氏红点鲑
	"palia_kr":         {diveStart, 18, 10, 33, 12, 9, 3.6, 1.16},  // 黑口红点鲑
	"palia_lud":        {diveStart, 20, 8, 35, 12, 8, 4.1, 1.21},   // 粗壮红点鲑
	"lenok_o":          {dashStart, 28, 9, 21, 16, 17, 3.1, 1.45},  // 细鳞鲑
	"lenok_t":          {dashStart, 30, 8, 20, 16, 19, 3.6, 1.57},  // 图们江细鳞鲑
	"a_grayling":       {dashStart, 29, 11, 13, 17, 22, 2.5, 1.45}, // 茴鱼
	"os_grayling":      {rollStart, 27, 14, 12, 16, 23, 2.3, 1.38}, // 东西伯利亚茴鱼
	"zs_grayling":      {dashStart, 31, 9, 14, 18, 20, 2.6, 1.49},  // 北极茴鱼

	// 白鲑、白北鲑和白鲑属小型鱼。快速回转或短距离潜游。
	"a_omul":      {dashStart, 27, 8, 17, 21, 13, 2.7, 1.41},  // 秋白鲑
	"b_omul":      {dashStart, 29, 7, 20, 19, 14, 3.1, 1.5},   // 贝加尔白鲑
	"chir":        {diveStart, 20, 8, 29, 18, 9, 3.6, 1.22},   // 宽鼻白鲑
	"muksun":      {dashStart, 23, 8, 24, 20, 12, 3.2, 1.32},  // 穆松白鲑
	"nelma":       {dashStart, 34, 8, 18, 19, 21, 4.2, 1.84},  // 白北鲑
	"peled":       {freeStart, 23, 9, 18, 22, 13, 2.7, 1.18},  // 高白鲑
	"ripus":       {dashStart, 26, 7, 13, 24, 14, 2.0, 1.25},  // 拉多加白鲑
	"sig":         {dashStart, 25, 9, 19, 19, 15, 2.8, 1.34},  // 沃尔霍夫白鲑
	"sig_black":   {diveStart, 21, 11, 24, 16, 10, 3.1, 1.21}, // 黑白鲑
	"sig_kuor":    {diveStart, 19, 8, 30, 16, 9, 3.4, 1.22},   // 廓里湖白鲑
	"sig_ludoga":  {dashStart, 24, 8, 23, 20, 12, 2.9, 1.32},  // 莱芒湖白鲑
	"sig_o_l":     {dashStart, 26, 9, 18, 21, 13, 2.6, 1.35},  // 拉多加湖湖泊白鲑
	"sig_ostr":    {rollStart, 22, 12, 20, 17, 14, 2.7, 1.24}, // 奥斯特罗格白鲑
	"sig_p":       {diveStart, 21, 9, 26, 17, 11, 3.2, 1.25},  // 驼背白鲑
	"sig_valaam":  {freeStart, 24, 10, 15, 23, 14, 2.1, 1.16}, // 瓦拉姆白鲑
	"sig_vouksa":  {dashStart, 28, 8, 17, 20, 16, 2.7, 1.41},  // 武克希白鲑
	"sv_sig":      {dashStart, 27, 9, 18, 19, 15, 2.9, 1.39},  // 斯维里河白鲑
	"syb_vendace": {dashStart, 25, 8, 11, 25, 12, 1.7, 1.14},  // 小白鲑
	"tugun":       {freeStart, 22, 6, 8, 24, 11, 1.1, 0.72},   // 图冈白鲑
	"valyok":      {freeStart, 23, 8, 17, 22, 11, 2.0, 1.11},  // 真柱白鮭
	"vendace":     {dashStart, 27, 6, 11, 22, 15, 1.6, 1.08},  // 欧白鲑
	"wfish":       {diveStart, 24, 9, 27, 17, 13, 4.0, 1.43},  // 白鲑鱼

	// 鲟、鳇、鲶和江鳕。大鱼长潜，鲶鱼增加原地转体。
	"beluga":      {diveStart, 14, 6, 48, 15, 3, 6.0, 1.28},  // 欧洲鳇
	"ch_beluga":   {diveStart, 16, 7, 45, 16, 4, 5.9, 1.32},  // 黑海欧洲鰉
	"kaluga":      {diveStart, 19, 7, 42, 15, 6, 5.8, 1.53},  // 达氏鳇
	"l_sturgeon":  {diveStart, 18, 8, 38, 15, 5, 5.1, 1.15},  // 拉多加鲟
	"osetr_balt":  {diveStart, 17, 6, 44, 17, 4, 5.7, 1.29},  // 波罗的海鲟鱼
	"osetr_ship":  {diveStart, 15, 9, 40, 14, 4, 5.2, 1.18},  // 裸腹鲟
	"p_sturgeon":  {diveStart, 17, 7, 43, 14, 3, 5.4, 1.23},  // 波斯鲟
	"r_sturgeon":  {diveStart, 18, 7, 41, 15, 5, 5.0, 1.16},  // 俄罗斯鲟
	"st_sturgeon": {dashStart, 23, 6, 34, 17, 6, 4.6, 1.37},  // 闪光鲟
	"sterlet":     {diveStart, 21, 8, 30, 16, 6, 3.5, 1.11},  // 小体鲟
	"syb_sterlet": {dashStart, 22, 7, 32, 15, 5, 3.7, 1.17},  // 西伯利亚小体鲟
	"zs_sturgeon": {diveStart, 16, 8, 43, 15, 3, 5.5, 1.21},  // 东西伯利亚鲟
	"a_catfish":   {rollStart, 12, 21, 30, 12, 3, 3.4, 0.89}, // 花鲶
	"ch_catfish":  {dashStart, 20, 16, 26, 13, 6, 3.8, 1.18}, // 斑点叉尾鮰
	"fhcatfish":   {diveStart, 12, 18, 41, 10, 2, 4.8, 0.98}, // 铲鮰
	"w_catfish":   {diveStart, 13, 19, 42, 10, 2, 5.6, 1.11}, // 欧洲六须鲇
	"w_catfish_a": {rollStart, 12, 22, 39, 12, 3, 5.3, 1.04}, // 白化鲇鱼
	"burbot":      {rollStart, 10, 25, 32, 11, 2, 3.7, 0.9},  // 江鳕

	// 鳗和七鳃鳗。侧向幅度小，扭转较多。
	"eel":          {rollStart, 8, 37, 21, 11, 3, 2.8, 1.01},  // 鳗鱼
	"conger":       {rollStart, 12, 32, 28, 10, 2, 4.2, 1.26}, // 欧洲康吉鳗
	"c_lamprey":    {rollStart, 6, 34, 12, 16, 2, 1.6, 0.57},  // 里海七鳃鳗
	"fe_lamprey":   {rollStart, 5, 32, 10, 18, 2, 1.1, 0.43},  // 雷氏七鳃鳗
	"u_lamprey":    {freeStart, 7, 30, 12, 16, 2, 1.3, 0.49},  // 乌克兰七鳃鳗
	"s_lamprey":    {rollStart, 6, 31, 11, 17, 1, 1.2, 0.45},  // 黑尾叉牙七鳃鳗
	"trid_lamprey": {rollStart, 7, 33, 10, 15, 2, 1.4, 0.51},  // 叉牙楔齿七鳃鰻
	"vjun":         {rollStart, 10, 29, 15, 12, 4, 1.6, 0.62}, // 泥鳅

	// 拟鲤、雅罗鱼与小型鱼。短促变向，不给小鱼套长时间冲刺。
	"c.roach":             {dashStart, 22, 8, 13, 24, 12, 1.9, 1.02},  // 常见拟鲤
	"roach":               {freeStart, 20, 9, 14, 23, 11, 1.8, 0.97},  // 拟鲤（旧键）
	"syb_roach":           {freeStart, 21, 7, 16, 24, 10, 1.7, 0.98},  // 湖拟鲤
	"rudd":                {dashStart, 25, 11, 13, 17, 17, 2.1, 1.11}, // 红鳍鱼
	"dace":                {dashStart, 26, 7, 10, 21, 14, 1.5, 1.03},  // 雅罗鱼
	"syb_elets":           {dashStart, 24, 8, 12, 18, 13, 1.6, 0.96},  // 贝加尔雅罗鱼
	"e.chub":              {dashStart, 28, 10, 17, 18, 18, 2.8, 1.43}, // 诸子鲦
	"s.orfe":              {dashStart, 26, 8, 20, 19, 16, 2.9, 1.35},  // 圆腹雅罗鱼
	"kutum":               {dashStart, 28, 6, 21, 19, 12, 3.1, 1.4},   // 库图拟鲤
	"vyrezub":             {diveStart, 23, 9, 26, 17, 10, 3.3, 1.29},  // 黑库图拟鲤
	"taran":               {dashStart, 27, 7, 15, 21, 13, 2.2, 1.32},  // 亚速海拟鲤
	"vobla":               {freeStart, 24, 8, 13, 23, 11, 1.9, 1.06},  // 里海拟鲤
	"sabrefish":           {dashStart, 32, 8, 10, 20, 21, 2.1, 1.46},  // 欧飘鱼
	"shemaya":             {dashStart, 29, 7, 9, 21, 16, 1.8, 1.21},   // 拟鲌
	"shemaya_cha":         {dashStart, 30, 6, 10, 22, 17, 1.7, 1.26},  // 黑海欧白鱼
	"c_bleak":             {freeStart, 25, 7, 7, 23, 18, 1.2, 0.91},   // 欧鲌
	"g_shad":              {dashStart, 29, 8, 11, 19, 17, 2.0, 1.28},  // 美洲真鰶
	"tiulka":              {freeStart, 20, 5, 6, 25, 12, 0.9, 0.57},   // 棱鲱
	"a_smelt":             {dashStart, 25, 6, 10, 20, 12, 1.4, 0.95},  // 亚洲胡瓜鱼
	"e_smelt":             {freeStart, 23, 7, 9, 22, 10, 1.3, 0.88},   // 胡瓜鱼
	"barb_toni":           {rollStart, 10, 20, 18, 13, 2, 1.2, 0.51},  // 董氏须鳅
	"golyan":              {freeStart, 21, 8, 9, 21, 9, 1.2, 0.73},    // 湖鱥
	"gudgeon":             {diveStart, 15, 8, 22, 15, 4, 1.3, 0.66},   // 常见鮈鱼
	"l_minnow":            {dashStart, 23, 6, 9, 19, 11, 1.2, 0.79},   // 湖大吻鱥
	"stickleback_ninesp":  {freeStart, 16, 9, 10, 19, 7, 1.1, 0.6},    // 九棘刺
	"stickleback_ss":      {dashStart, 18, 8, 12, 17, 8, 1.2, 0.65},   // 平腹多刺魚
	"stickleback_threesp": {freeStart, 20, 7, 10, 20, 10, 1.1, 0.69},  // 三刺鱼
	"syb_gudgeon":         {diveStart, 16, 7, 21, 16, 4, 1.4, 0.7},    // 犬首鮈
	"trib_h":              {dashStart, 22, 9, 16, 19, 11, 1.9, 1.01},  // 珠星三块鱼
	"bullhead_syb":        {freeStart, 10, 12, 22, 12, 1, 1.1, 0.44},  // 西伯利亚杜父鱼

	// 鲨、金枪鱼、剑鱼和中上层海鱼。远游型更偏横向持续冲锋。
	"thynnus_t":      {dashStart, 39, 4, 23, 18, 10, 5.6, 2.06},  // 北方蓝鳍金枪鱼
	"x_gladius":      {dashStart, 36, 9, 19, 17, 28, 5.1, 2.1},   // 剑鱼
	"lamna_n":        {dashStart, 33, 8, 23, 17, 14, 5.3, 1.94},  // 鼠鲨
	"katran":         {rollStart, 21, 18, 21, 14, 8, 3.3, 1.32},  // 白斑角鲨
	"c_anguineus":    {rollStart, 11, 23, 33, 11, 1, 4.3, 1.02},  // 皱鳃鲨
	"cetorhinus_m":   {diveStart, 14, 4, 43, 25, 2, 6.0, 1.03},   // 姥鲨
	"somniosus_m":    {diveStart, 10, 6, 49, 19, 1, 5.9, 0.76},   // 小头睡鲨
	"lampris_g":      {dashStart, 24, 11, 28, 17, 10, 4.8, 1.57}, // 斑点月鱼
	"makrel":         {dashStart, 36, 7, 11, 21, 17, 2.7, 1.73},  // 大西洋鲭
	"atl_herring":    {dashStart, 30, 7, 12, 21, 17, 2.1, 1.39},  // 大西洋鲱
	"b_herring":      {dashStart, 28, 8, 13, 20, 15, 2.0, 1.32},  // 勃氏西鯡
	"c_herring":      {freeStart, 26, 8, 9, 22, 16, 1.6, 1.14},   // 里海西鲱
	"cha_herring":    {dashStart, 31, 7, 10, 23, 17, 2.0, 1.47},  // 长体西鯡
	"k_herring":      {dashStart, 29, 8, 14, 20, 14, 2.3, 1.4},   // 黑背西鲱
	"s_saurus":       {dashStart, 33, 5, 10, 20, 18, 2.0, 1.53},  // 竹刀鱼
	"sardina_p":      {freeStart, 28, 7, 8, 21, 15, 1.4, 1.12},   // 沙丁鱼
	"b_scabbardfish": {rollStart, 20, 22, 18, 13, 8, 3.1, 1.34},  // 黑等鳍叉尾带鱼
	"centroloph_n":   {diveStart, 23, 9, 31, 16, 7, 4.2, 1.41},   // 黑长鲳
	"alfonsino":      {dashStart, 22, 10, 25, 17, 8, 3.3, 1.28},  // 十指金眼鲷

	// 鳕、海鲈与礁岩底栖鱼。在持续压竿之间穿插短冲和翻身。
	"atl_cod":     {diveStart, 17, 10, 38, 16, 4, 4.9, 1.2},  // 大西洋鳕
	"coalfish":    {dashStart, 28, 8, 23, 18, 12, 4.0, 1.57}, // 绿青鳕
	"meagre":      {diveStart, 23, 10, 34, 15, 6, 5.3, 1.42}, // 大西洋白姑鱼
	"menek":       {diveStart, 13, 13, 39, 13, 3, 4.4, 0.97}, // 单鳍鳕
	"merlang":     {dashStart, 24, 8, 20, 18, 8, 2.5, 1.24},  // 牙鳕
	"merluza":     {dashStart, 26, 10, 24, 15, 9, 3.3, 1.39}, // 欧洲无须鳕
	"m_molva":     {diveStart, 15, 15, 34, 13, 3, 4.7, 1.11}, // 魣鳕
	"molva":       {diveStart, 17, 13, 33, 15, 4, 4.5, 1.16}, // 蓝魣鳕
	"macrourus_b": {rollStart, 14, 16, 27, 15, 4, 2.9, 0.98}, // 北大西洋长尾鳕
	"piksha":      {diveStart, 21, 9, 30, 17, 5, 3.7, 1.26},  // 黑线鳕
	"pollachius":  {dashStart, 30, 9, 19, 17, 13, 3.7, 1.63}, // 青鳕
	"poutassou":   {dashStart, 26, 7, 14, 22, 11, 2.2, 1.22}, // 蓝鳕
	"m_scorpius":  {rollStart, 10, 16, 30, 12, 2, 2.4, 0.76}, // 短角大杜父鱼
	"d_zubatka":   {rollStart, 14, 24, 29, 10, 3, 3.8, 1.03}, // 小齿狼鱼
	"m_zubatka":   {diveStart, 15, 21, 33, 11, 2, 4.3, 1.09}, // 花狼鱼
	"p_zubatka":   {rollStart, 12, 26, 31, 10, 3, 4.0, 1.02}, // 大西洋狼鳚
	"zoarces_v":   {rollStart, 11, 24, 17, 14, 3, 1.9, 0.77}, // 绵鳚
	"lycodes_e":   {rollStart, 10, 23, 23, 12, 2, 2.5, 0.84}, // 伊氏狼绵鳚
	"lycodes_s":   {rollStart, 9, 25, 19, 13, 2, 2.1, 0.79},  // 半裸狼绵鳚
	"chimaera":    {diveStart, 17, 12, 27, 13, 3, 2.7, 0.94}, // 大西洋银鲛
	"himant_g":    {rollStart, 12, 17, 29, 12, 2, 3.2, 0.92}, // 多指鞭冠𩽾𩾌
	"lophius_p":   {diveStart, 11, 15, 42, 10, 1, 4.8, 0.83}, // 钓鮟鱇
	"pinagor":     {rollStart, 9, 17, 34, 11, 2, 3.0, 0.71},  // 圆鳍鱼
	"polyprion":   {diveStart, 18, 13, 38, 12, 3, 4.6, 1.21}, // 石斑鱼
	"red_fish":    {rollStart, 14, 15, 25, 14, 4, 2.7, 0.93}, // 海平鲉
	"sebastes_m":  {diveStart, 16, 13, 28, 15, 4, 3.1, 1.02}, // 尖吻平鲉
	"sebastes_n":  {diveStart, 17, 14, 32, 13, 3, 3.5, 1.08}, // 北海平鲉

	// 鳐和比目鱼。底层守位，短距离横切。
	"ambl_h":      {diveStart, 13, 4, 46, 15, 1, 4.5, 0.85}, // 极北鳐
	"ambl_r":      {diveStart, 15, 5, 43, 16, 1, 4.8, 0.93}, // 钝头鳐
	"halibut_b":   {diveStart, 19, 8, 39, 13, 2, 4.7, 1.19}, // 马舌鲽
	"halibut_w":   {diveStart, 21, 7, 42, 14, 2, 5.8, 1.37}, // 庸鲽
	"hippoglos_p": {dashStart, 19, 9, 29, 15, 3, 3.1, 1.12}, // 长拟庸鲽
	"lh_kambala":  {diveStart, 14, 7, 34, 15, 2, 2.8, 0.91}, // 长吻黄盖鲽
	"sea_kambala": {diveStart, 16, 8, 35, 13, 3, 3.2, 0.99}, // 鲽鱼
	"turbot":      {diveStart, 18, 6, 38, 16, 2, 4.0, 1.07}, // 大菱鲆

	// 其他渔获。鱿鱼侧冲，蛙短冲，甲壳类小幅移动，贝类随线缓动。
	"c_squid":           {dashStart, 33, 0, 19, 15, 0, 2.3, 1.42},  // 欧洲鱿鱼
	"frog":              {dashStart, 22, 5, 12, 18, 23, 1.4, 0.76}, // 青蛙
	"crawfish":          {freeStart, 6, 0, 15, 19, 0, 1.2, 0.29},   // 河鳌虾
	"ed_crab":           {freeStart, 4, 0, 24, 16, 0, 1.5, 0.19},   // 食用蟹
	"rk_crab":           {freeStart, 5, 0, 31, 14, 0, 2.0, 0.24},   // 帝王蟹
	"chlamys_isl":       {freeStart, 0, 0, 16, 28, 0, 1.3, 0.12},   // 冰岛海扇蛤
	"dreissena":         {freeStart, 0, 0, 12, 32, 0, 1.0, 0.05},   // 河斑马纹贻贝
	"freshwater_mussel": {freeStart, 0, 0, 14, 30, 0, 1.2, 0.06},   // 珠蚌
	"mytilus_ed":        {freeStart, 0, 0, 11, 34, 0, 1.1, 0.04},   // 贻贝
	"ostrea_ed":         {freeStart, 0, 0, 17, 26, 0, 1.4, 0.05},   // 牡蛎
}
