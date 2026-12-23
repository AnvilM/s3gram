import { i18n } from '@/shared/i18n'

const BYTE_UNITS = ['b', 'kb', 'mb', 'gb', 'tb'] as const

/** Time units from the largest, each with its length in seconds. */
const TIME_UNITS = [
  ['day', 86_400],
  ['hour', 3_600],
  ['minute', 60],
  ['second', 1],
] as const

const locale = () => i18n.global.locale.value

const largestUnit = (seconds: number) => TIME_UNITS.find(([, size]) => seconds >= size) ?? TIME_UNITS[3]

export function number(value: number): string {
  return new Intl.NumberFormat(locale()).format(value)
}

export function bytes(value: number): string {
  let amount = value
  let unit = 0
  while (amount >= 1024 && unit < BYTE_UNITS.length - 1) {
    amount /= 1024
    unit += 1
  }
  const digits = new Intl.NumberFormat(locale(), { maximumFractionDigits: 1 }).format(amount)
  return `${digits}\u00a0${i18n.global.t(`unit.${BYTE_UNITS[unit]}`)}`
}

export function duration(seconds: number): string {
  const [unit, size] = largestUnit(seconds)
  return new Intl.NumberFormat(locale(), { style: 'unit', unit, unitDisplay: 'long' }).format(
    Math.floor(seconds / size),
  )
}

/** Day, month and year. */
export function date(value: string | number | Date): string {
  const parts = new Intl.DateTimeFormat(locale(), {
    day: 'numeric',
    month: 'long',
    year: 'numeric',
  }).formatToParts(new Date(value))
  // The Russian "г." after the year would double the full stop of a sentence.
  if (parts.at(-1)?.type === 'literal') parts.pop()
  return parts.map((part) => part.value).join('')
}

export function dateTime(value: string | number | Date): string {
  return new Intl.DateTimeFormat(locale(), {
    day: 'numeric',
    month: 'long',
    hour: '2-digit',
    minute: '2-digit',
  }).format(new Date(value))
}

/** The distance from `now` to a date, such as "5 minutes ago". */
export function relative(date: Date | number, now: number = Date.now()): string {
  const seconds = (Number(date) - now) / 1000
  const [unit, size] = largestUnit(Math.abs(seconds))
  return new Intl.RelativeTimeFormat(locale()).format(Math.trunc(seconds / size), unit)
}
