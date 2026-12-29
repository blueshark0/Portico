package infrastructure

import (
	"log"

	"portico/internal/shared/storage"
	modelpricing "portico/resources/model-pricing"
)

// PricingOverrideFileName 指向数据目录中的 LiteLLM 覆盖文件，应用只读，留给用户维护。
const PricingOverrideFileName = "model_prices_and_context_window.json"

// NewPricingService 为日志写入、费用回填和自定义价格管理提供同一实例。
// 内置表解析失败时返回 nil，写入器留空费用列，待下次启动回填。
func NewPricingService() *modelpricing.Service {
	path, err := storage.AppDataPath(PricingOverrideFileName)
	if err != nil {
		log.Printf("[model-pricing] 无法定位覆盖文件，只使用内置价格表: %v\n", err)
		svc, newErr := modelpricing.NewService()
		if newErr != nil {
			log.Printf("[model-pricing] 定价服务初始化失败: %v\n", newErr)
		}
		return svc
	}
	svc, err := modelpricing.NewServiceWithFile(path)
	if err != nil {
		log.Printf("[model-pricing] 定价服务初始化失败: %v\n", err)
	}
	return svc
}
