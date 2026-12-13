package gameserver

import (
	_ "embed"
	"encoding/json"

	"rf4server/internal/store"
)

// tools/mail_previews.py 根据客户端预览索引生成，只记录默认资源名无法解析的物品。
//
//go:embed assets/mail_previews.json
var mailPreviewGroups []byte

var mailPreviewOverrides = func() map[string]string {
	var groups map[string][]string
	if err := json.Unmarshal(mailPreviewGroups, &groups); err != nil {
		panic(err)
	}
	overrides := make(map[string]string)
	for preview, ids := range groups {
		for _, id := range ids {
			overrides[id] = preview
		}
	}
	return overrides
}()

func mailPreview(def *store.ItemDef) string {
	if preview := mailPreviewOverrides[def.ItemID]; preview != "" {
		return preview
	}
	if asset, _ := defAttrs(def)["icjbboidfga"].(string); asset != "" {
		return asset
	}
	return def.ItemID
}
