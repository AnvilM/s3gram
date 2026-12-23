import type { CreatedAccessKey } from '@/entities/access-key'

/** Saves the key as an AWS credentials file. */
export function downloadCredentials({ access_key_id, secret_access_key }: CreatedAccessKey) {
  const text = `[default]\naws_access_key_id = ${access_key_id}\naws_secret_access_key = ${secret_access_key}\n`
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }))
  const link = document.createElement('a')
  link.href = url
  link.download = `s3gram-credentials-${access_key_id}.ini`
  link.click()
  URL.revokeObjectURL(url)
}
