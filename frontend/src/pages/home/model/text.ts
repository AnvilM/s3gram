import { i18n } from '@/shared/i18n'
import type { Notice } from './notices'

export const noticeTitle = ({ id, params, count }: Notice): string =>
  count === undefined
    ? i18n.global.t(`home.notice.${id}.title`, params)
    : i18n.global.t(`home.notice.${id}.title`, params, { plural: count })

export const noticeText = ({ id, params }: Notice): string =>
  i18n.global.t(`home.notice.${id}.text`, params)
