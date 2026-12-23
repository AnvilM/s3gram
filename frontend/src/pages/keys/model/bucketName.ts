const PATTERN = /^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/
const IPV4 = /^((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)$/

/** The naming rules s3 applies when it creates a bucket. */
export const isBucketName = (name: string) =>
  PATTERN.test(name) && name !== 'healthz' && !IPV4.test(name)
