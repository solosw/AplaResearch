import { ref, type MaybeRefOrGetter } from 'vue'

// Use the upstream initials fallback without disclosing authors to avatar services.
export function useAvatarImage(
  _email: MaybeRefOrGetter<string>,
  _avatarUrl: MaybeRefOrGetter<string>,
  _size: MaybeRefOrGetter<number>,
) {
  return { resolvedUrl: ref<string | null>(null), onImageError: () => {} }
}
