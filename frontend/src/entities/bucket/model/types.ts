export interface Bucket {
  bucket: string
  objects: number
  bytes: number
  damaged_objects: number
}

export interface Dedup {
  unique_bytes: number
  saved_bytes: number
}

export interface Multipart {
  uploads: number
  parts: number
  bytes: number
  oldest_age_seconds: number | null
}
