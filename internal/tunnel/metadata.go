package tunnel

// SessionMetadata 随内部 OPEN 传递。LoginEpoch 取自网关凭据，其他字段由
// 扩展提供，主服只保存这份只读快照，不据此改变玩家身份或原版规则。
type SessionMetadata struct {
	LoginEpoch   int64    `json:"loginEpoch,omitempty"`
	APIVersion   string   `json:"apiVersion,omitempty"`
	ClientID     string   `json:"clientId,omitempty"`
	ContentHash  string   `json:"contentHash,omitempty"`
	ModIDs       []string `json:"modIds,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}
