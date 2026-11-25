package domain

import (
	"fmt"

	"portico/internal/shared/kernel"
)

// ResolveDefaultProvider 解析会话未绑定时使用的默认供应商，并校验它能服务本次请求。
// 错误信息面向用户展示。
func (p RouteProfile) ResolveDefaultProvider(requestedModel string) (*Provider, error) {
	provider := p.DefaultProvider()
	if provider == nil {
		return nil, fmt.Errorf("未配置默认供应商")
	}
	return provider, provider.checkServable(requestedModel)
}

// ResolveBoundProvider 按会话绑定的稳定标识解析供应商。标识永不复用，所以供应商
// 被删除后同名重建、或改名之后，都不会把旧会话错配到别的上游。
func (p RouteProfile) ResolveBoundProvider(id kernel.ProviderID, requestedModel string) (*Provider, error) {
	provider := p.FindProviderByID(id)
	if provider == nil {
		return nil, fmt.Errorf("会话绑定的供应商 %s 已不存在", id)
	}
	return provider, provider.checkServable(requestedModel)
}

// checkServable 校验归档状态、配置完整性与模型支持：归档或配置不完整的供应商
// 不能被解析为默认或会话绑定供应商。
func (p *Provider) checkServable(requestedModel string) error {
	if p.Archived {
		return fmt.Errorf("供应商 %s 已归档", p.Name)
	}
	if p.APIURL == "" || p.EffectiveAPIKey() == "" {
		return fmt.Errorf("供应商 %s 配置不完整", p.Name)
	}
	if requestedModel != "" && !p.IsModelSupported(requestedModel) {
		return fmt.Errorf("供应商 %s 不支持模型 %s", p.Name, requestedModel)
	}
	return nil
}

// ModelRewrite 是一次请求的模型改写决策结果。
type ModelRewrite struct {
	// EffectiveModel 是发往供应商的有效模型名（经 ModelMapping 映射）。
	EffectiveModel string
	// ShouldRewriteBody 表示请求体中的 model 字段需要替换。
	ShouldRewriteBody bool
}

// PlanModelRewrite 计算有效模型与请求体是否需要改写。forceRewrite 用于
// 模型同时出现在路径与请求体的平台（如 Gemini）：即使模型未被映射，
// 请求体内的模型名也需要按平台格式规范化重写。
func (p *Provider) PlanModelRewrite(requestedModel string, bodyHasModelField, forceRewrite bool) ModelRewrite {
	effective := p.GetEffectiveModel(requestedModel)
	should := requestedModel != "" && bodyHasModelField &&
		(effective != requestedModel || forceRewrite)
	return ModelRewrite{EffectiveModel: effective, ShouldRewriteBody: should}
}
