package plugins

// 核对回执和撤回旧版 MCP 连接时，须沿用各客户端的别名。
func (r Resource) target(c string) string {
	if r.Kind == "mcp" && r.Aliases[c] != "" {
		return r.Aliases[c]
	}
	return r.Name
}
