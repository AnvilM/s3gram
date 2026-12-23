import type { MaybeRefOrGetter } from 'vue'
import type { AccessKey } from '@/entities/access-key'
import type { Bucket } from '@/entities/bucket'
import { api, usePolledQuery } from '@/shared/api'

export const KEYS_LIST = ['keys', 'list'] as const

export const useKeysQuery = () =>
  usePolledQuery(KEYS_LIST, async () => (await api<{ items: AccessKey[] }>('/iam/access-keys')).items, {
    stopOnUnavailable: false,
  })

/** The names of the existing buckets. */
export const useBucketsQuery = (enabled: MaybeRefOrGetter<boolean>) =>
  usePolledQuery(
    ['keys', 'buckets'],
    async () => (await api<{ items: Bucket[] }>('/s3/buckets')).items.map((item) => item.bucket),
    { stopOnUnavailable: false, enabled },
  )
