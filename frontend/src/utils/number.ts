export const formatTokenCount = (value?: number | null): string => {
  if (value === undefined || value === null || Number.isNaN(value)) {
    return '0'
  }
  if (value >= 1_000_000) {
    return `${(value / 1_000_000).toFixed(1)}M`
  }
  if (value >= 1_000) {
    return `${(value / 1_000).toFixed(1)}k`
  }
  return String(value)
}
