package infrastructure

import (
	"log"

	"portico/internal/shared/storage"
	modelpricing "portico/resources/model-pricing"
)

// PricingOverrideFileName 是用户手写的价格覆盖文件（LiteLLM 格式），位于数据目录下。
// 它的优先级高于内置表与下载表，低于界面里设置的自定义价格；应用从不改写它。
const PricingOverrideFileName = "model_prices_and_context_window.json"

// NewPricingService 构建应用唯一的定价服务：内置价格表，加上可选的覆盖文件。
// 写入、成本维护与自定义价格共用这一个实例。内置表损坏（只可能是构建问题）时返回 nil，
// 写入器会把费用列留空，等下次启动的维护回填。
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
