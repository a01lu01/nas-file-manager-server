// A number belongs to the Server's calendar day, independently of the reader's timezone.
type Row = { id: string; taskNumber?: string }
type Translate = (key: string, params?: Record<string, string | number>) => string
const pattern = /^([MI])(\d{2})(\d{2})(\d{3,19})-(\d{4})$/

function parts(row: Row) {
  const match = pattern.exec(row.taskNumber ?? '')
  if (!match || /^0+$/.test(match[4])) return null
  const [, , month, day, , year] = match
  const stamp = year + '-' + month + '-' + day
  const time = Date.parse(stamp)
  return Number.isFinite(time) && new Date(time).toISOString().startsWith(stamp) ? match : null
}

export function validNumber(row: Row) {
  return parts(row)?.[0]
}

export function mixedNumbers(rows: { kind: string }[]) {
  return rows.some(r => r.kind === 'preview') && rows.some(r => r.kind !== 'preview')
}

export function taskLabel(row: Row, t: Translate, mixed = false) {
  const match = parts(row)
  if (!match) return row.id.slice(0, 8)
  const [, category, month, day, ordinal] = match
  return t('dailyTaskLabel', {
    month: Number(month), day: Number(day), number: ordinal.replace(/^0+/, ''),
    kind: t(mixed ? 'dailyTask' + category : 'dailyTask'),
  })
}

export function matchesNumber(row: Row, needle: string, t?: Translate) {
  if (!row.taskNumber || !needle) return false
  const query = needle.replace(/\s+/g, '')
  return [validNumber(row), t && taskLabel(row, t), t && taskLabel(row, t, true)]
    .some(value => value?.toLowerCase().replace(/\s+/g, '').includes(query))
}
