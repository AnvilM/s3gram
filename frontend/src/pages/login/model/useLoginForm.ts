import { useMutation } from '@tanstack/vue-query'
import { ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { errorStatus } from '@/shared/api'
import { token } from '@/shared/auth'
import { verifyToken } from '../api/verifyToken'

/** A header value cannot carry spaces or non-ASCII characters, so such a token is never sent. */
const SENDABLE = /^[\x21-\x7e]+$/

export function useLoginForm(focusInput: () => void) {
  const router = useRouter()
  const value = ref('')
  const error = ref<'emptyToken' | 'badToken'>()
  const serverDown = ref(false)

  function reject(reason: 'emptyToken' | 'badToken') {
    error.value = reason
    focusInput()
  }

  const { mutate, isPending } = useMutation({
    mutationFn: verifyToken,
    onSuccess: (_data, accepted) => {
      token.value = accepted
      router.replace('/')
    },
    onError: (failure) => {
      if (errorStatus(failure) === 401) reject('badToken')
      else serverDown.value = true
    },
  })

  function submit() {
    if (isPending.value) return
    serverDown.value = false
    error.value = undefined
    const candidate = value.value.trim()
    if (!candidate) reject('emptyToken')
    else if (!SENDABLE.test(candidate)) reject('badToken')
    else mutate(candidate)
  }

  function retry() {
    focusInput()
    submit()
  }

  function validateOnBlur() {
    if (!isPending.value && !value.value.trim()) error.value = 'emptyToken'
  }

  // After an error the field is validated as the user types.
  watch(value, (next) => {
    serverDown.value = false
    if (error.value) error.value = next.trim() ? undefined : 'emptyToken'
  })

  return { value, error, serverDown, isPending, submit, retry, validateOnBlur }
}
