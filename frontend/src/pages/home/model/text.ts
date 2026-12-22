import { i18n } from '@/shared/i18n'
import { number } from '@/shared/lib/format'
import type { Notice } from './notices'

/** A message in one of its plural forms, with the grouped count as {n}. */
export const plural = (key: string, count: number): string =>
  i18n.global.t(key, { n: number(count) }, { plural: count })

/** A counted noun, such as "3 groups". */
export const counted = (noun: string, count: number) => plural(`home.count.${noun}`, count)

export const noticeTitle = ({ id, params, count }: Notice): string =>
  count === undefined
    ? i18n.global.t(`home.notice.${id}.title`, params)
    : i18n.global.t(`home.notice.${id}.title`, params, { plural: count })

export const noticeText = ({ id, params }: Notice): string =>
  i18n.global.t(`home.notice.${id}.text`, params)
