import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick, reactive } from 'vue'
import AccountBillingView from '../AccountBillingView.vue'
import AccountBillingEditView from '../AccountBillingEditView.vue'
import type { BillingAccountList, BillingAccountUpdate } from '@/api/accountBilling'

const mocks = vi.hoisted(() => ({
  push: vi.fn(),
  replace: vi.fn(),
  getBillingAccount: vi.fn(),
  listUsers: vi.fn(),
  updateResourceOwner: vi.fn(),
  getCatalog: vi.fn(),
  listBillingAccounts: vi.fn(),
  syncBillingAccounts: vi.fn(),
  updateBillingAccount: vi.fn(),
  updateBillingHistory: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
}))

vi.mock('vue-router', async importOriginal => ({
  ...await importOriginal<typeof import('vue-router')>(),
  useRouter: () => ({ push: mocks.push, replace: mocks.replace }),
}))
vi.mock('@/api/admin/users', () => ({ default: { list: mocks.listUsers }, list: mocks.listUsers }))
vi.mock('@/api/resourceOwnership', () => ({ updateResourceOwner: mocks.updateResourceOwner }))
vi.mock('@/api/accountBilling', () => ({
  getBillingAccount: mocks.getBillingAccount,
  getCatalog: mocks.getCatalog,
  listBillingAccounts: mocks.listBillingAccounts,
  syncBillingAccounts: mocks.syncBillingAccounts,
  updateBillingAccount: mocks.updateBillingAccount,
  updateBillingHistory: mocks.updateBillingHistory,
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess: mocks.showSuccess, showError: mocks.showError }),
}))

const mountView = (edit = false) => mount(edit ? AccountBillingEditView : AccountBillingView, {
  props: edit ? { accountId: 42 } : {},
  global: {
    stubs: {
      AppLayout: { template: '<main><slot /></main>' },
      Select: {
        props: ['options', 'modelValue'],
        emits: ['update:modelValue', 'search'],
        template: `<div>
          <input aria-label="搜索用户" @input="$emit('search', $event.target.value)" />
          <select aria-label="选择用户" @change="$emit('update:modelValue', Number($event.target.value))">
            <option v-for="opt in options" :value="opt.value" :key="opt.value">{{ opt.label }}</option>
          </select>
        </div>`,
      },
      BaseDialog: {
        props: ['show'],
        template: '<section v-if="show"><slot /><slot name="footer" /></section>',
      },
    },
  },
})

let wrapper: ReturnType<typeof mountView> | undefined
let ledger: BillingAccountList

beforeEach(() => {
  vi.resetAllMocks()
  window.history.replaceState({}, '')
  // This account retains a January 30 anchor; February temporarily uses its
  // last day. The backend may roll the same reactive row while editing is open.
  ledger = reactive<BillingAccountList>({
    month: '2027-02',
    items: [{
      account_id: 42,
      account_name: 'Monthly renewal account',
      account_email: 'ai-only@example.com',
      owner: { id: 5, username: 'Alice', email: 'owner@example.com' },
      platform: 'openai',
      renewal_date: '2027-02-28',
      plan_id: null,
      plan_name: null,
      price: 100,
      cost: 60,
      payer_id: null,
      payer_name: null,
      payment_status: 'unpaid',
      history: [],
    }],
    summary: {
      paid_count: 0,
      paid_total_amount: 0,
      paid_total_cost: 0,
      paid_profit: 0,
      projected_total_amount: 100,
      projected_total_cost: 60,
      projected_profit: 40,
      unpaid_count: 1,
      due_soon_count: 0,
      payers: [],
    },
  })
  mocks.getCatalog.mockResolvedValue({ plans: [], payers: [] })
  mocks.getBillingAccount.mockImplementation(async () => ({
    today: ledger.month + '-14',
    renewal_day: 30,
    account: ledger.items[0],
    owner_groups: ['用户分组甲', '用户分组乙'],
    linked_accounts: [
      { id: 42, name: 'Monthly renewal account', email: 'ai-only@example.com', groups: [] },
      { id: 43, name: 'Other account', email: 'other@example.com', groups: [
        { name: '旧分组', owner_id: 5 }, { name: '保留分组', owner_id: 8 },
      ] },
    ],
  }))
  mocks.listUsers.mockResolvedValue({ items: [ledger.items[0]!.owner, { id: 8, username: 'Bob', email: 'bob@example.com' }] })
  mocks.listBillingAccounts.mockResolvedValue(ledger)
  mocks.updateBillingAccount.mockImplementation(async () => ledger.items[0])
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

async function openEditorThenRollMonth() {
  wrapper = mountView(true)
  await flushPromises()
  expect(wrapper.get<HTMLInputElement>('#account-billing-edit input[type="date"]').element.value)
    .toBe('2027-02-28')

  ledger.month = '2027-03'
  ledger.items[0]!.renewal_date = '2027-03-30'
  await nextTick()
  expect(wrapper.text()).toContain('2027-03-30')
  // The open form must retain the date the administrator actually saw, even
  // though its source row has advanced to the next month's original anchor.
  expect(wrapper.get<HTMLInputElement>('#account-billing-edit input[type="date"]').element.value)
    .toBe('2027-02-28')
  return wrapper
}

async function submit(): Promise<BillingAccountUpdate> {
  await wrapper!.get('#account-billing-edit').trigger('submit')
  await flushPromises()
  expect(mocks.updateBillingAccount).toHaveBeenCalledTimes(1)
  expect(mocks.updateBillingAccount.mock.calls[0]![0]).toBe(42)
  expect(mocks.showError).not.toHaveBeenCalled()
  expect(mocks.showSuccess).toHaveBeenCalledWith('账号支付信息已保存')
  return mocks.updateBillingAccount.mock.calls[0]![1] as BillingAccountUpdate
}

describe('account billing renewal edits across a month rollover', () => {
  it('keeps user and AI searches separate and combines both on the same row', async () => {
    ledger.items.push({
      ...ledger.items[0]!, account_id: 43, account_name: 'Backup', account_email: 'backup@example.com',
      owner: { id: 8, username: 'Bob', email: 'bob@example.com' },
    })
    wrapper = mountView()
    await flushPromises()
    const user = wrapper.get('[aria-label="搜索用户"]')
    const account = wrapper.get('[aria-label="搜索 AI 账号"]')
    await user.setValue('ai-only@')
    expect(wrapper.get('tbody').text()).toContain('没有匹配的账号')
    await user.setValue(' ALIce ')
    expect(wrapper.get('tbody').text()).toContain('ai-only@example.com')
    expect(wrapper.get('tbody').text()).not.toContain('backup@example.com')
    await account.setValue('Backup')
    expect(wrapper.get('tbody').text()).toContain('没有匹配的账号')
    await user.setValue('')
    expect(wrapper.get('tbody').text()).toContain('bob@example.com')
    await account.setValue('Owner@EXAMPLE')
    expect(wrapper.get('tbody').text()).toContain('没有匹配的账号')
    await account.setValue('OpenAI')
    expect(wrapper.findAll('tbody tr')).toHaveLength(2)
    await user.setValue('Owner@EXAMPLE')
    await account.setValue(' AI-ONLY@ ')
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    expect(wrapper.get('tbody').text()).toContain('ai-only@example.com')
    expect(mocks.listBillingAccounts).toHaveBeenCalledTimes(1)
  })

  it('restores both searches after editing and supports separate searches in history', async () => {
    wrapper = mountView()
    await flushPromises()
    await wrapper.get('[aria-label="搜索用户"]').setValue('alice')
    await wrapper.get('[aria-label="搜索 AI 账号"]').setValue('ai-only@')
    await wrapper.get('tbody button').trigger('click')
    expect(mocks.push).toHaveBeenCalledWith(expect.objectContaining({
      name: 'AdminAccountBillingEdit', params: { id: 42 },
    }))
    expect(wrapper.find('#account-billing-edit').exists()).toBe(false)
    wrapper.unmount()
    wrapper = mountView()
    await flushPromises()
    const user = wrapper.get<HTMLInputElement>('[aria-label="搜索用户"]')
    const account = wrapper.get<HTMLInputElement>('[aria-label="搜索 AI 账号"]')
    expect(user.element.value).toBe('alice')
    expect(account.element.value).toBe('ai-only@')
    await wrapper.get('input[type="month"]').setValue('2027-01')
    await flushPromises()
    await user.setValue('owner@')
    await account.setValue('AI-ONLY')
    expect(wrapper.get('tbody').text()).toContain('owner@example.com')
    await account.setValue('owner@')
    expect(wrapper.get('tbody').text()).toContain('没有匹配的账号')
  })

  it.each([
    ['2027-01-31', '2027-02-28', '2027-03-31'],
    ['2028-01-31', '2028-02-29', '2028-03-31'],
    ['2027-12-15', '2028-01-15', '2028-02-15'],
  ])('advances %s without editing billing status or amounts', async (date, first, second) => {
    ledger.items[0]!.renewal_date = date
    wrapper = mountView(true)
    await flushPromises()
    const button = wrapper.get('#account-billing-edit button[type="button"]')
    await button.trigger('click')
    expect(wrapper.get<HTMLInputElement>('#billing-date').element.value).toBe(first)
    await button.trigger('click')
    expect(wrapper.get<HTMLInputElement>('#billing-date').element.value).toBe(second)
    expect(mocks.updateBillingAccount).not.toHaveBeenCalled()
    expect(await submit()).toMatchObject({
      price: 100, cost: 60, payment_status: 'unpaid', date_only: true,
      renewal_date: second, renewal_date_changed: true,
    })
  })

  it('advances the actual deadline even if the displayed month has rolled to the same target', async () => {
    ledger.items[0]!.valid_through = '2027-01-30'
    wrapper = mountView(true)
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('#billing-date').element.value).toBe('2027-01-30')
    await wrapper.get('#account-billing-edit button[type="button"]').trigger('click')
    expect(await submit()).toMatchObject({ renewal_date: '2027-02-28', renewal_day: 30, renewal_date_changed: true })
  })

  it('restores the saved day after February and resets it after manual date entry', async () => {
    wrapper = mountView(true)
    await flushPromises()
    const date = wrapper.get<HTMLInputElement>('#billing-date')
    const next = wrapper.get('#account-billing-edit button[type="button"]')
    await next.trigger('click')
    expect(date.element.value).toBe('2027-03-30')
    await date.setValue('2027-03-06')
    await next.trigger('click')
    expect(date.element.value).toBe('2027-04-06')
    await wrapper.get('[data-testid="billing-status"]').setValue('paid')
    const request = await submit()
    expect(request).toMatchObject({ payment_status: 'paid', renewal_date: '2027-04-06' })
    expect(request.date_only).toBeUndefined()
    expect(request.renewal_day).toBeUndefined()
  })

  it('uses the business calendar date when the account has no date or owner', async () => {
    ledger.items[0]!.renewal_date = null
    ledger.items[0]!.owner = undefined
    wrapper = mountView(true)
    await flushPromises()
    expect(wrapper.text()).toContain('未分配所属用户')
    await wrapper.get('#account-billing-edit button[type="button"]').trigger('click')
    expect(await submit()).toMatchObject({ renewal_date: '2027-03-14', date_only: true })
  })

  it('does not rewrite the bill when no fields have changed', async () => {
    wrapper = mountView(true)
    await flushPromises()
    await wrapper.get('#account-billing-edit').trigger('submit')
    expect(mocks.updateBillingAccount).not.toHaveBeenCalled()
    expect(mocks.replace).toHaveBeenCalledWith({ name: 'AdminAccountBilling' })
  })

  it('shows owner and account groups and transfers only the selected account without losing unsaved input', async () => {
    wrapper = mountView(true)
    await flushPromises()
    for (const value of ['Alice', 'owner@example.com', '用户分组乙', 'other@example.com', '旧分组']) {
      expect(wrapper.text()).toContain(value)
    }
    await wrapper.get('#billing-date').setValue('2027-03-20')
    await wrapper.get('[data-account-id="43"] button').trigger('click')
    await flushPromises()
    await wrapper.get('[aria-label="搜索用户"]').setValue('bob')
    await flushPromises()
    expect(mocks.listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({
      status: 'active', search: 'bob',
    }), expect.anything())
    const users = wrapper.get('[aria-label="选择用户"]')
    expect(users.text()).not.toContain('Alice')
    await users.setValue('8')
    expect(wrapper.text()).toContain('将解除分组关联：旧分组')
    expect(wrapper.text()).not.toContain('将解除分组关联：旧分组、保留分组')
    const confirm = wrapper.findAll('button').find(b => b.text() === '确认迁移')!
    mocks.updateResourceOwner.mockRejectedValueOnce(new Error('分组引用冲突'))
    await confirm.trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('分组引用冲突')
    mocks.updateResourceOwner.mockResolvedValueOnce({ user_id: 8, email: 'bob@example.com' })
    await confirm.trigger('click')
    await flushPromises()
    expect(mocks.updateResourceOwner).toHaveBeenCalledWith('accounts', 43, 8)
    expect(mocks.getBillingAccount).toHaveBeenCalledTimes(2)
    expect(wrapper.get<HTMLInputElement>('#billing-date').element.value).toBe('2027-03-20')
    expect(mocks.updateBillingAccount).not.toHaveBeenCalled()
  })

  it('shows the actual expired API deadline even when the displayed renewal month has advanced', async () => {
    ledger.items[0]!.renewal_date = '2027-03-30'
    ledger.items[0]!.valid_through = '2027-02-28'
    ledger.items[0]!.expired = true
    wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('tbody').text()).toContain('2027-03-30')
    expect(wrapper.get('[data-testid="billing-api-validity"]').text()).toContain('API已到期 · 有效期至 2027-02-28')
  })

  it('keeps the current API deadline available through its full day', async () => {
    ledger.items[0]!.valid_through = '2027-02-28'
    ledger.items[0]!.expired = false
    wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('[data-testid="billing-api-validity"]').text()).toContain('API未到期 · 有效期至 2027-02-28')
  })

  it('keeps legacy records without validity metadata compatible', async () => {
    wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-testid="billing-api-validity"]').exists()).toBe(false)
  })

  it('preserves the existing renewal schedule when only the price changes in an old form', async () => {
    const view = await openEditorThenRollMonth()
    await view.get('#account-billing-edit input[type="number"]').setValue('125.50')

    expect(await submit()).toMatchObject({
      price: 125.5,
      renewal_date: '2027-02-28',
      renewal_date_changed: false,
    })
  })

  it('marks a manually changed renewal date as an explicit schedule change', async () => {
    const view = await openEditorThenRollMonth()
    await view.get('#account-billing-edit input[type="date"]').setValue('2027-03-15')

    expect(await submit()).toMatchObject({
      renewal_date: '2027-03-15',
      renewal_date_changed: true,
    })
  })

  it('sends an explicit null renewal date when the administrator clears it', async () => {
    const view = await openEditorThenRollMonth()
    await view.get('#account-billing-edit input[type="date"]').setValue('')

    expect(await submit()).toMatchObject({
      renewal_date: null,
      renewal_date_changed: true,
    })
  })
})
