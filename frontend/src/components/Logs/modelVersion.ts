const MODEL_ALIAS_SUFFIX = /-latest$/i
const MODEL_DATE_SUFFIX = /-(?:\d{8}|\d{4}-\d{2}-\d{2})$/

const withoutAlias = (model: string) => model.replace(MODEL_ALIAS_SUFFIX, '')
const withoutDate = (model: string) => model.replace(MODEL_DATE_SUFFIX, '')

// 同一模型的别名与带日期快照不算不一致；两个不同的显式日期版本仍需标注。
export const isModelMismatch = (targetModel: string, responseModel: string): boolean => {
  const target = targetModel.trim()
  const response = responseModel.trim()
  if (!target || !response || target === response) return false

  const targetAlias = withoutAlias(target)
  const responseAlias = withoutAlias(response)
  if (targetAlias === responseAlias) return false

  const targetHasDate = MODEL_DATE_SUFFIX.test(targetAlias)
  const responseHasDate = MODEL_DATE_SUFFIX.test(responseAlias)
  return targetHasDate === responseHasDate || withoutDate(targetAlias) !== withoutDate(responseAlias)
}
