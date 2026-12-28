<template>
  <section class="card min-w-0 overflow-hidden" aria-label="账号归属">
    <div class="p-5">
      <div class="flex flex-wrap items-center gap-2">
        <h2 class="font-semibold">当前所属用户</h2>
        <span v-if="owner" class="text-xs text-gray-500 dark:text-gray-400">#{{ owner.id }}</span>
      </div>
      <dl v-if="owner" class="mt-4 grid gap-4 text-sm sm:grid-cols-2 lg:grid-cols-3">
        <div>
          <dt class="text-xs text-gray-500 dark:text-gray-400">用户名</dt>
          <dd class="mt-1 break-all">{{ owner.username || '未设置' }}</dd>
        </div>
        <div>
          <dt class="text-xs text-gray-500 dark:text-gray-400">用户邮箱</dt>
          <dd class="mt-1 break-all">{{ owner.email || '未设置' }}</dd>
        </div>
        <div>
          <dt class="text-xs text-gray-500 dark:text-gray-400">用户分组</dt>
          <dd class="mt-1 break-all">{{ detail.owner_groups.join('、') || '无分组' }}</dd>
        </div>
      </dl>
      <p v-else class="mt-2 text-sm text-gray-500 dark:text-gray-400">未分配所属用户，可在下方选择用户。</p>
    </div>
    <div class="border-t border-gray-100 px-5 py-4 dark:border-dark-700">
      <h2 class="mb-2 font-semibold">{{ owner ? '已绑定的 AI 账号' : 'AI 账号' }}（{{ detail.linked_accounts.length }}）</h2>
      <div class="account-row hidden text-xs text-gray-500 dark:text-gray-400 md:grid" aria-hidden="true">
        <span>账号名称</span><span>AI 账号邮箱</span><span>账号分组</span><span>操作</span>
      </div>
      <div class="max-h-[38rem] overflow-y-auto md:max-h-96">
        <div v-for="account in detail.linked_accounts" :key="account.id" class="border-t border-gray-100 dark:border-dark-700">
          <div class="account-row grid text-sm" :data-account-id="account.id">
            <div class="break-all font-medium">
              {{ account.name }}
              <span v-if="account.id === detail.account.account_id" class="badge badge-primary ml-1">当前编辑</span>
              <span class="ml-1 text-xs text-gray-500 dark:text-gray-400">#{{ account.id }}</span>
            </div>
            <div class="break-all">
              <span class="mr-2 text-gray-500 md:hidden">AI 账号邮箱</span>{{ account.email || '未设置' }}
            </div>
            <div class="break-all">
              <span class="mr-2 text-gray-500 md:hidden">账号分组</span>{{ account.groups.map(g => g.name).join('、') || '未分组' }}
            </div>
            <button
              type="button"
              class="justify-self-start whitespace-nowrap font-medium text-primary-600 hover:underline dark:text-primary-400"
              :disabled="disabled || saving"
              :aria-expanded="source?.id === account.id"
              @click="toggle(account)"
            >
              {{ source?.id === account.id ? '取消' : owner ? '迁移账号' : '分配用户' }}
            </button>
          </div>
          <div v-if="source?.id === account.id" class="mb-3 space-y-3 rounded-lg bg-gray-50 p-4 dark:bg-dark-900">
            <label class="block text-sm font-medium" for="billing-target">选择目标用户</label>
            <div class="flex flex-col gap-3 sm:flex-row">
              <Select
                id="billing-target"
                v-model="target"
                class="min-w-0 flex-1"
                aria-label="选择目标用户"
                placeholder="搜索用户名或邮箱"
                search-placeholder="搜索用户名或邮箱"
                :options="users"
                :loading="searching"
                :disabled="disabled || saving"
                remote
                @search="searchUsers"
              />
              <button
                class="btn btn-primary shrink-0"
                type="button"
                :disabled="disabled || saving || !selected"
                @click="transfer"
              >
                {{ saving ? '处理中…' : owner ? '确认迁移' : '确认分配' }}
              </button>
            </div>
            <div class="space-y-1 break-all text-xs leading-5 text-gray-600 dark:text-gray-300">
              <p v-if="selected">{{ account.email || account.name }} → {{ selected.label }}</p>
              <p v-if="removedGroups.length" class="text-amber-700 dark:text-amber-400">
                将解除分组关联：{{ removedGroups.join('、') }}
              </p>
              <p>确认后立即生效，只保留目标用户的分组关联。账单随账号转移，支付信息需单独保存。</p>
            </div>
            <p v-if="error" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import { list as listUsers } from '@/api/admin/users'
import { updateResourceOwner } from '@/api/resourceOwnership'
import type { BillingAccountDetail, LinkedBillingAccount } from '@/api/accountBilling'
import { extractApiErrorMessage } from '@/utils/apiError'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ detail: BillingAccountDetail; disabled: boolean }>()
const emit = defineEmits<{ transferred: []; busy: [value: boolean] }>()
const app = useAppStore()
const owner = computed(() => props.detail.account.owner)
const source = ref<LinkedBillingAccount>()
const target = ref<number | null>(null)
const saving = ref(false)
const searching = ref(false)
const error = ref('')
const users = ref<SelectOption[]>([])
const selected = computed(() => users.value.find(u => u.value === target.value))
const removedGroups = computed(() => selected.value
  ? source.value?.groups.filter(g => g.owner_id !== target.value).map(g => g.name) ?? []
  : [])
let controller: AbortController | undefined

function toggle(account?: LinkedBillingAccount) {
  controller?.abort()
  source.value = account?.id === source.value?.id ? undefined : account
  target.value = null
  error.value = ''
  users.value = []
  if (source.value) void searchUsers('')
}

async function searchUsers(query: string) {
  controller?.abort()
  const current = new AbortController()
  controller = current
  searching.value = true
  target.value = null
  users.value = []
  error.value = ''
  try {
    const result = await listUsers(1, 20, {
      status: 'active', search: query.trim(), include_subscriptions: false,
    }, { signal: current.signal })
    if (!current.signal.aborted) {
      users.value = result.items.filter(user => user.id !== owner.value?.id).map(user => ({
        value: user.id,
        label: [user.username, user.email, `#${user.id}`].filter(Boolean).join(' · '),
      }))
    }
  } catch (err) {
    if (!current.signal.aborted) error.value = extractApiErrorMessage(err, '搜索用户失败')
  } finally {
    if (controller === current) searching.value = false
  }
}

async function transfer() {
  if (!source.value || !selected.value || !target.value || target.value === owner.value?.id ||
    props.disabled || saving.value) return
  saving.value = true
  emit('busy', true)
  try {
    const result = await updateResourceOwner('accounts', source.value.id, target.value)
    app.showSuccess(`AI 账号已转给 ${result.email || result.username || '#' + result.user_id}`)
    toggle()
    emit('transferred')
  } catch (err) {
    error.value = extractApiErrorMessage(err, '迁移失败，请检查账号关联后重试')
  } finally {
    saving.value = false
    emit('busy', false)
  }
}

watch(() => props.detail, () => toggle())
onUnmounted(() => controller?.abort())
</script>

<style scoped>
.account-row {
  @apply items-center gap-2 py-3 md:gap-4;
  grid-template-columns: minmax(0, 1fr);
}
@media (min-width: 768px) {
  .account-row {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.2fr) minmax(0, 1fr) 5rem;
  }
}
</style>
