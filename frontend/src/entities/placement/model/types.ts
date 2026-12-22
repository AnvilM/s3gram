export type WarningCode =
  | 'no_upload_bot'
  | 'no_inbox_chat'
  | 'no_storage_chat'
  | 'no_copy_bot'
  | 'inbox_without_upload_bot'
  | 'storage_without_copy_bot'
  | 'copy_source_unreachable'

export interface PlacementWarning {
  code: WarningCode
  chat_id: number | null
}

export interface Placement {
  upload_bot_ids: number[]
  inbox_chat_ids: number[]
  copy_bot_ids: number[]
  storage_chat_ids: number[]
}
