// 用量总览和会话列表按金额大小调整显示精度。
export const formatUsd = (value?: number | null): string => {
  if (value === undefined || value === null || Number.isNaN(value)) {
    return '$0.0000'
  }
  if (value >= 1) {
    return `$${value.toFixed(2)}`
  }
  if (value >= 0.01) {
    return `$${value.toFixed(3)}`
  }
  return `$${value.toFixed(4)}`
}

// 请求日志和会话追踪使用固定精度，便于核对小额费用。
export const formatUsdPrecise = (value?: number | null): string => {
  const amount = value === undefined || value === null || Number.isNaN(value) ? 0 : value
  return `$${amount.toFixed(4)}`
}
