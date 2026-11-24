package application

// UpstreamStatus 供 UI 轮询的状态快照。
type UpstreamStatus struct {
	ServerID  int64  `json:"serverId"`
	State     string `json:"state"`
	ToolCount int    `json:"toolCount"`
	Error     string `json:"error,omitempty"`
}

// ToolInfo 单个已发布工具的快照，供 UI 工具清单与诊断页展示。
// InputSchema 是发布到下游的（已消毒）JSON Schema 字符串，与 tools/list 下发一致。
type ToolInfo struct {
	ServerID     int64  `json:"serverId"`
	ServerName   string `json:"serverName"`
	PublicName   string `json:"publicName"`
	UpstreamName string `json:"upstreamName"`
	Description  string `json:"description"`
	InputSchema  string `json:"inputSchema"`
	ReadOnly     bool   `json:"readOnly"`
	Destructive  bool   `json:"destructive"`
}

// GatewayRuntimeSnapshot 在调用方已持有最新目录时省略完整工具清单，避免 UI 每次
// 轮询都传输 InputSchema。CatalogChanged 用于区分“目录被清空”和“目录未变化”。
type GatewayRuntimeSnapshot struct {
	Statuses        []UpstreamStatus `json:"statuses"`
	CatalogRevision uint64           `json:"catalogRevision"`
	CatalogChanged  bool             `json:"catalogChanged"`
	Tools           []ToolInfo       `json:"tools,omitempty"`
}

// ToolCatalog 全部上游已发布工具的快照（按 serverID、公共名排序，输出稳定），
// 供 UI 工具清单与诊断页使用。
func (a *Aggregator) ToolCatalog() []ToolInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]ToolInfo{}, a.catalog...)
}

func (a *Aggregator) RuntimeSnapshot(knownRevision uint64) GatewayRuntimeSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	snapshot := GatewayRuntimeSnapshot{
		Statuses: a.statusesLocked(), CatalogRevision: a.catalogRevision,
		CatalogChanged: knownRevision != a.catalogRevision,
	}
	if snapshot.CatalogChanged {
		snapshot.Tools = append([]ToolInfo{}, a.catalog...)
	}
	return snapshot
}

// Statuses 全部上游（含 disabled）的状态快照。
func (a *Aggregator) Statuses() []UpstreamStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statusesLocked()
}

func (a *Aggregator) statusesLocked() []UpstreamStatus {
	statuses := make([]UpstreamStatus, 0, len(a.ups))
	for id, up := range a.ups {
		statuses = append(statuses, UpstreamStatus{
			ServerID:  id,
			State:     up.state,
			ToolCount: len(up.toolNames),
			Error:     up.err,
		})
	}
	return statuses
}
