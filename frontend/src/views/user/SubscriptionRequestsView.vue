<template>
  <AppLayout>
    <div v-if="canRequest" class="mx-auto max-w-5xl space-y-6">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <h1 class="text-xl font-semibold text-gray-900 dark:text-white">申请订阅账号</h1>
        <button
          type="button"
          class="btn btn-secondary"
          :disabled="loading || saving"
          data-testid="subscription-request-refresh"
          @click="load"
        >刷新</button>
      </div>

      <p v-if="error" class="rounded-xl bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300" role="alert">{{ error }}</p>
      <div v-if="loading" class="card py-12 text-center text-sm text-gray-500 dark:text-dark-400" role="status">正在加载…</div>

      <div v-if="loaded && !loading" class="grid items-start gap-6 lg:grid-cols-5">
        <section class="card space-y-5 p-5 sm:p-6 lg:col-span-2">
          <div v-if="pending" class="rounded-xl bg-gray-50 p-4 dark:bg-dark-900" data-testid="current-subscription-request">
            <div class="flex items-center justify-between gap-2">
              <h2 class="text-sm font-medium text-gray-700 dark:text-gray-300">当前申请</h2>
              <span class="badge badge-warning">待处理</span>
            </div>
            <p class="mt-3 break-words text-sm font-medium text-gray-900 dark:text-white">{{ pending.platform }} / {{ pending.plan_name }}</p>
            <p class="mt-1 text-sm tabular-nums text-gray-700 dark:text-gray-300">¥{{ money(pending.price) }}</p>
          </div>

          <form id="subscription-request-form" class="space-y-5" @submit.prevent="submit">
            <label class="block text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ pending ? '修改申请套餐' : '申请套餐' }}
              <select v-model="planId" class="input mt-2" required :disabled="saving || !plans.length" aria-label="申请套餐">
                <option :value="null" disabled>{{ plans.length ? '请选择套餐' : '暂无可申请套餐' }}</option>
                <option v-for="plan in plans" :key="plan.id" :value="plan.id">{{ plan.platform }} / {{ plan.name }} · ¥{{ money(plan.price) }}</option>
              </select>
            </label>
            <button
              class="btn btn-primary w-full"
              type="submit"
              :disabled="saving || !selectedPlan || pending?.plan_id === planId"
              data-testid="subscription-request-submit"
            >{{ saving ? '保存中…' : pending ? '保存修改' : '提交申请' }}</button>
          </form>
        </section>

        <section class="card overflow-hidden lg:col-span-3">
          <h2 class="border-b border-gray-100 px-5 py-4 text-base font-semibold text-gray-900 dark:border-dark-700 dark:text-white sm:px-6">申请记录</h2>
          <div v-if="completedRequests.length" class="divide-y divide-gray-100 dark:divide-dark-700">
            <div v-for="item in completedRequests" :key="item.id" class="space-y-2 px-5 py-4 text-sm sm:px-6" data-testid="completed-subscription-request">
              <div class="flex items-start justify-between gap-3">
                <p class="min-w-0 break-words font-medium text-gray-900 dark:text-white">{{ item.platform }} / {{ item.plan_name }}</p>
                <span class="badge badge-success shrink-0">已完成</span>
              </div>
              <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-dark-400">
                <span class="tabular-nums">¥{{ money(item.price) }}</span>
                <time :datetime="item.completed_at || item.created_at">{{ formatDate(item.completed_at || item.created_at) }}</time>
              </div>
            </div>
          </div>
          <p v-else class="px-5 py-12 text-center text-sm text-gray-500 dark:text-dark-400">暂无已完成的申请记录</p>
        </section>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import {
  createSubscriptionRequest,
  getSubscriptionRequestPlans,
  getSubscriptionRequests,
  updateSubscriptionRequest,
  type SubscriptionRequest,
  type SubscriptionRequestPlan,
} from '@/api/subscriptionRequests'

const auth = useAuthStore()
const app = useAppStore()
const canRequest = computed(() => auth.isAuthenticated && !auth.isAdmin && auth.user?.role === 'user')
const loading = ref(false)
const loaded = ref(false)
const saving = ref(false)
const error = ref('')
const plans = ref<SubscriptionRequestPlan[]>([])
const requests = ref<SubscriptionRequest[]>([])
const planId = ref<number | null>(null)
const pending = computed(() => requests.value.find(item => item.status === 'pending'))
const completedRequests = computed(() => requests.value.filter(item => item.status === 'completed'))
const selectedPlan = computed(() => plans.value.find(plan => plan.id === planId.value))
let generation = 0

const money = (value: number) => Number(value).toFixed(2)
const formatDate = (value: string) => new Date(value).toLocaleString('zh-CN', { hour12: false })
const message = (err: unknown) => (err as { message?: string })?.message || '操作失败，请重试'

async function load() {
  if (!canRequest.value) return false
  const current = ++generation
  const userId = auth.user?.id
  loading.value = true
  loaded.value = false
  error.value = ''
  try {
    const [catalog, history] = await Promise.all([getSubscriptionRequestPlans(), getSubscriptionRequests()])
    if (current !== generation || userId !== auth.user?.id || !canRequest.value) return false
    plans.value = catalog.plans
    requests.value = history.items
    planId.value = plans.value.find(plan => plan.id === pending.value?.plan_id)?.id ?? plans.value[0]?.id ?? null
    loaded.value = true
    return true
  } catch (err) {
    if (current === generation) error.value = message(err)
    return false
  } finally {
    if (current === generation) loading.value = false
  }
}

async function submit() {
  if (!canRequest.value || !loaded.value || loading.value || saving.value || !selectedPlan.value || pending.value?.plan_id === planId.value) return
  const current = generation
  const userId = auth.user?.id
  const existing = pending.value
  saving.value = true
  error.value = ''
  try {
    const result = existing
      ? await updateSubscriptionRequest(existing.id, selectedPlan.value.id)
      : await createSubscriptionRequest(selectedPlan.value.id)
    if (current !== generation || userId !== auth.user?.id || !canRequest.value) return
    requests.value = [result, ...requests.value.filter(item => item.id !== result.id)]
    planId.value = result.status === 'pending' ? result.plan_id : plans.value[0]?.id ?? null
    app.showSuccess(existing ? '申请已更新' : '申请已提交')
  } catch (err) {
    if (current !== generation || userId !== auth.user?.id || !canRequest.value) return
    const failure = message(err)
    if ((err as { status?: number })?.status === 409) {
      saving.value = false
      if (!await load()) return
    }
    error.value = failure
  } finally {
    if (current === generation) saving.value = false
  }
}

watch([() => auth.user?.id, canRequest], () => {
  ++generation
  loaded.value = false
  loading.value = false
  saving.value = false
  plans.value = []
  requests.value = []
  planId.value = null
  error.value = ''
  void load()
}, { immediate: true })

onBeforeUnmount(() => { ++generation })
</script>
