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

// legacyProviderNamespace 是旧数据换算标识所用的 UUIDv5 命名空间。
// 已升级设备上的存量数据、v1 云端快照与旧 JSON 配置都依赖同一换算结果，
// 这个常量与 LegacyProviderID 的拼接规则发布后都不可修改。
var legacyProviderNamespace = uuid.MustParse("6f1d3c2a-9b47-4e58-8a0c-5d2e7f9b1c34")

// LegacyProviderID 把旧数据里的"平台 + 名称"换算成稳定标识。旧版本禁止改名，
// 名称在平台内唯一，所以它就是旧数据事实上的标识；各库迁移、v1 快照解码、
// 旧 JSON 导入独立换算都会得到同一结果，彼此不需要互相读取。
// 只能在这些格式边界使用，运行时路径不得据名称推导标识。
func LegacyProviderID(platform Platform, legacyName string) ProviderID {
	return ProviderID(uuid.NewSHA1(legacyProviderNamespace, []byte(platform.String()+"\x1f"+legacyName)).String())
}
