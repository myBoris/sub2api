<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-5">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="min-w-0">
          <h1 class="text-xl font-semibold">编辑账号支付信息</h1>
          <p v-if="detail" class="mt-1 break-all text-sm text-gray-500 dark:text-gray-400">
            {{ detail.account.account_name }} · #{{ accountId }}
            <span v-if="detail.account.account_email"> · {{ detail.account.account_email }}</span>
          </p>
        </div>
        <button class="btn btn-secondary" :disabled="busy" @click="back">返回列表</button>
      </div>

      <div v-if="error" role="alert" class="card flex flex-wrap items-center justify-between gap-3 p-4 text-sm text-red-600">
        {{ error }}
        <button class="btn btn-secondary" :disabled="busy" @click="load(!!detail)">重新加载</button>
      </div>
      <p v-if="loading" role="status" class="py-6 text-center text-sm text-gray-500">正在加载账号信息…</p>
      <template v-if="detail && !error">
        <BillingAccountOwnership
          :key="accountId"
          :detail="detail"
          :disabled="saving || loading"
          @busy="transferring = $event"
          @transferred="load(true)"
        />

        <form id="account-billing-edit" class="card p-5" @submit.prevent="save">
          <fieldset :disabled="busy" class="min-w-0 space-y-5">
            <legend class="text-base font-semibold">支付与续费</legend>
            <div class="grid gap-5 md:grid-cols-2">
              <div class="min-w-0">
                <label for="billing-date" class="block text-sm">续费日期 / API 有效期至</label>
                <div class="mt-2 flex items-center gap-2">
                  <input
                    id="billing-date"
                    v-model="form.renewal_date"
                    type="date"
                    min="2000-01-01"
                    max="9999-12-31"
                    class="input min-w-0 flex-1"
                    @input="shortcutDay = 0"
                  />
                  <button type="button" class="btn btn-secondary shrink-0" :disabled="!nextDate" @click="advanceMonth">
                    下个月
                  </button>
                </div>
                <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400">
                  当前 API 截止日
                  <span :class="{ 'text-red-600 dark:text-red-400': detail.account.expired }">
                    {{ detail.account.valid_through || '未设置' }}{{ detail.account.expired ? '（已到期）' : '' }}
                  </span>
                  · 本期续费日 {{ detail.account.renewal_date || '未设置' }}
                </p>
                <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">
                  按所选日期顺延一个月，短月取月末。{{ !form.renewal_date ? '未选日期时从今天起算。' : '' }}保存后生效。
                </p>
              </div>
              <label class="block text-sm">
                {{ detail.today.slice(0, 7) }} 支付状态
                <select v-model="form.payment_status" class="input mt-2" data-testid="billing-status">
                  <option value="unpaid">当月未支付</option>
                  <option value="paid">当月已支付</option>
                </select>
              </label>
              <label class="block text-sm">
                AI 平台 / 套餐
                <select v-model="form.plan_id" class="input mt-2" data-testid="billing-plan" @change="applyPlan">
                  <option :value="null">未选择套餐</option>
                  <option v-for="plan in catalog.plans" :key="plan.id" :value="plan.id">
                    {{ plan.platform }} / {{ plan.name }} · ¥{{ Number(plan.price).toFixed(2) }}
                  </option>
                </select>
                <span class="mt-2 block text-xs text-gray-500 dark:text-gray-400">选择套餐会带入售价和成本，可按账号调整。</span>
              </label>
              <label class="block text-sm">
                订阅代付者
                <select v-model="form.payer_id" class="input mt-2">
                  <option :value="null">未指定</option>
                  <option v-for="payer in catalog.payers" :key="payer.id" :value="payer.id">
                    {{ payer.name }}
                  </option>
                </select>
              </label>
              <label class="block text-sm">
                售价（人民币）
                <input v-model.number="form.price" type="number" min="0" max="99999999" step="0.01" required class="input mt-2" />
              </label>
              <label class="block text-sm">
                成本（人民币）
                <input v-model.number="form.cost" type="number" min="0" max="99999999" step="0.01" required class="input mt-2" />
              </label>
            </div>
            <div class="flex justify-end gap-3 border-t border-gray-100 pt-4 dark:border-dark-700">
              <button type="button" class="btn btn-secondary" @click="back">取消</button>
              <button type="submit" class="btn btn-primary">{{ saving ? '保存中…' : '保存' }}</button>
            </div>
          </fieldset>
        </form>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import BillingAccountOwnership from './BillingAccountOwnership.vue'
import { useAppStore } from '@/stores/app'
import {
  getBillingAccount, getCatalog, updateBillingAccount,
  type BillingAccountDetail, type BillingCatalog, type BillingPaymentStatus,
} from '@/api/accountBilling'

const props = defineProps<{ accountId: number }>()
const app = useAppStore()
const router = useRouter()
const detail = ref<BillingAccountDetail>()
const catalog = ref<BillingCatalog>({ plans: [], payers: [] })
const loading = ref(false)
const saving = ref(false)
const transferring = ref(false)
const busy = computed(() => loading.value || saving.value || transferring.value)
const error = ref('')
const form = reactive({
  renewal_date: '',
  plan_id: null as number | null,
  price: 0,
  cost: 0,
  payer_id: null as number | null,
  payment_status: 'unpaid' as BillingPaymentStatus,
})
const original = ref({ ...form })
const shortcutDay = ref(0)

function back() {
  if (window.history.state?.fromBillingList) router.back()
  else void router.replace({ name: 'AdminAccountBilling' })
}

let request = 0
async function load(keepForm = false) {
  const id = props.accountId
  const current = ++request
  if (!keepForm) detail.value = undefined
  error.value = ''
  loading.value = true
  try {
    if (!Number.isSafeInteger(id) || id <= 0) throw new Error('无效的账号 ID')
    const [result, options] = await Promise.all([getBillingAccount(id), keepForm ? null : getCatalog()])
    if (current !== request) return
    detail.value = result
    if (options) catalog.value = options
    if (keepForm) return
    const a = result.account
    Object.assign(form, {
      renewal_date: (a.valid_through ?? a.renewal_date)?.slice(0, 10) ?? '',
      plan_id: a.plan_id,
      price: a.price,
      cost: a.cost,
      payer_id: a.payer_id,
      payment_status: a.payment_status,
    })
    original.value = { ...form }
    shortcutDay.value = 0
  } catch (err) {
    if (current === request) error.value = (err as Error).message || '加载账号失败'
  } finally {
    if (current === request) loading.value = false
  }
}

watch(() => props.accountId, () => load(), { immediate: true })

// UTC calendar arithmetic avoids local timezone shifts and Date.setMonth overflow.
const nextDate = computed(() => {
  const base = form.renewal_date || detail.value?.today
  if (!base || base >= '9999-12-01') return null
  const [year, month, day] = base.split('-').map(Number)
  const anchor = form.renewal_date && base === original.value.renewal_date ? detail.value?.renewal_day : 0
  const last = new Date(Date.UTC(year, month, 0)).getUTCDate()
  const targetDay = shortcutDay.value || (anchor && day === Math.min(anchor, last) ? anchor : day)
  const next = new Date(Date.UTC(year, month + 1, 0))
  next.setUTCDate(Math.min(targetDay, next.getUTCDate()))
  return { date: next.toISOString().slice(0, 10), day: targetDay }
})

function advanceMonth() {
  const next = nextDate.value
  if (!next) return
  shortcutDay.value = next.day
  form.renewal_date = next.date
}

function applyPlan() {
  const plan = catalog.value.plans.find(p => p.id === form.plan_id)
  if (plan) {
    form.price = plan.price
    form.cost = plan.cost
  }
}

async function save() {
  if (!detail.value || busy.value || error.value ||
    !Number.isFinite(form.price) || form.price < 0 || !Number.isFinite(form.cost) || form.cost < 0) return
  const id = props.accountId
  const before = original.value
  const changed = form.renewal_date !== before.renewal_date
  const billingUnchanged = form.plan_id === before.plan_id && form.price === before.price &&
    form.cost === before.cost && form.payer_id === before.payer_id && form.payment_status === before.payment_status
  if (billingUnchanged && !changed) return back()
  saving.value = true
  try {
    await updateBillingAccount(id, {
      ...form,
      renewal_date: form.renewal_date || null,
      renewal_date_changed: changed,
      ...(billingUnchanged && { date_only: true }),
      ...(changed && shortcutDay.value > Number(form.renewal_date.slice(-2)) && { renewal_day: shortcutDay.value }),
    })
    app.showSuccess('账号支付信息已保存')
    if (id === props.accountId) back()
  } catch (err) {
    app.showError((err as Error).message || '保存失败，请重试')
  } finally {
    saving.value = false
  }
}
</script>
