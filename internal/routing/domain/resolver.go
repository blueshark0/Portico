package domain

import (
	"fmt"

	"portico/internal/shared/kernel"
)

// ResolveDefaultProvider 的错误信息由中继直接返回给客户端。
func (p RouteProfile) ResolveDefaultProvider(requestedModel string) (*Provider, error) {
	provider := p.DefaultProvider()
	if provider == nil {
		return nil, fmt.Errorf("未配置默认供应商")
	}
	return provider, provider.checkServable(requestedModel)
}

// ResolveBoundProvider 只认稳定标识，防止同名重建的供应商接收旧会话。
func (p RouteProfile) ResolveBoundProvider(id kernel.ProviderID, requestedModel string) (*Provider, error) {
	provider := p.FindProviderByID(id)
	if provider == nil {
		return nil, fmt.Errorf("会话绑定的供应商 %s 已不存在", id)
	}
	return provider, provider.checkServable(requestedModel)
}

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

type ModelRewrite struct {
	EffectiveModel string
	// 即使路径中的模型名改变，也只改写请求体中已有的模型字段。
	ShouldRewriteBody bool
}

// Gemini 即使没有模型映射，也要用 forceRewrite 规范化请求体中已有的模型名。
func (p *Provider) PlanModelRewrite(requestedModel string, bodyHasModelField, forceRewrite bool) ModelRewrite {
	effective := p.GetEffectiveModel(requestedModel)
	should := requestedModel != "" && bodyHasModelField &&
		(effective != requestedModel || forceRewrite)
	return ModelRewrite{EffectiveModel: effective, ShouldRewriteBody: should}
}
