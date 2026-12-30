package kernel

import "github.com/google/uuid"

// ProviderID 是供应商的稳定标识：由后端生成，创建后不可变，永不复用，跨设备唯一。
// 会话绑定、请求日志、默认供应商、快照等一切跨上下文引用都只认它；供应商名称
// 只是可修改的展示属性，不能再用来做关联。
type ProviderID string

func (id ProviderID) String() string {
	return string(id)
}

func (id ProviderID) IsZero() bool {
	return id == ""
}

// NewProviderID 为新建供应商生成随机标识。删除后同名重建得到的是全新标识，
// 旧会话绑定与历史用量不会被继承。
func NewProviderID() ProviderID {
	return ProviderID(uuid.NewString())
}

// 各库迁移、v1 云端快照和旧 JSON 导入必须生成相同的标识。
// UUIDv5 命名空间和输入拼接规则发布后均不可更改。
var legacyProviderNamespace = uuid.MustParse("6f1d3c2a-9b47-4e58-8a0c-5d2e7f9b1c34")

// LegacyProviderID 仅用于转换旧数据，包括尚未回填标识的日志。
// 旧版名称在平台内唯一且不可修改。运行时禁止用现有供应商的名称推导标识。
func LegacyProviderID(platform Platform, legacyName string) ProviderID {
	return ProviderID(uuid.NewSHA1(legacyProviderNamespace, []byte(platform.String()+"\x1f"+legacyName)).String())
}
