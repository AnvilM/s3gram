import type { StatusData } from './useStatusData'

export type PageMode = 'down' | 'load' | 'new' | 'ok'

interface PageState {
  unreachable: boolean
  loading: boolean
  data: StatusData
}

/** Nothing is added to the installation yet: no bot, no chat, no object. */
const isEmpty = ({ bots, chats, buckets, down }: StatusData) =>
  !down.tgpool &&
  !down.s3 &&
  bots?.length === 0 &&
  chats?.length === 0 &&
  buckets?.every((bucket) => bucket.objects === 0) === true

export function pageMode({ unreachable, loading, data }: PageState): PageMode {
  if (unreachable) return 'down'
  if (loading) return 'load'
  return isEmpty(data) ? 'new' : 'ok'
}
