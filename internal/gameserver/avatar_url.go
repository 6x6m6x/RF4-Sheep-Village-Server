package gameserver

import "strings"

// publicAvatarURL 把 profile.avatar 里保存的 URL 补成客户端能直接加载的
// 完整地址。后台/个人中心上传后写入的是相对路径 /avatars/<name>，客户端
// 不会自行拼接域名，必须由服务端下发绝对 URL。
//
// 已是 http(s) 的保持原样（兼容后台手工填的完整 URL），空值仍为空。
func publicAvatarURL(raw, base string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		return raw
	}
	base = strings.TrimSpace(base)
	if base == "" {
		base = "https://api.rf4game.ru"
	}
	if strings.HasPrefix(raw, "/") {
		return strings.TrimRight(base, "/") + raw
	}
	return strings.TrimRight(base, "/") + "/" + raw
}

// avatarBaseURL 返回补相对头像路径用的基准地址。
// 配置加载时会用网关对外地址 + 明文兼容口自动填充；这里保留兜底值。
func (s *Server) avatarBaseURL() string {
	if base := strings.TrimSpace(s.cfg.AvatarBaseURL); base != "" {
		return base
	}
	return "https://api.rf4game.ru"
}

// defaultAvatarPath 是内置默认头像（工作目录 avatars/default.png，经网关/portal
// 的 /avatars/ 静态服务对外提供）。所有玩家未单独设置头像时统一展示这张图。
const defaultAvatarPath = "/avatars/default.png"

// avatarURLFor 依次尝试：玩家自己的头像 → game.avatar_url 全局头像 → 内置默认头像。
// 最后一层保证任何玩家（哪怕完全没配 avatar）都能拿到一个可加载的头像 URL。
func (s *Server) avatarURLFor(raw string) string {
	if url := publicAvatarURL(raw, s.avatarBaseURL()); url != "" {
		return url
	}
	if global := strings.TrimSpace(s.cfg.AvatarURL); global != "" {
		return global
	}
	return publicAvatarURL(defaultAvatarPath, s.avatarBaseURL())
}
