import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import type { Component } from 'vue'
import AccountBillingView from '../AccountBillingView.vue'
import AccountBillingEditView from '../AccountBillingEditView.vue'
import BillingCatalogView from '../BillingCatalogView.vue'
import type { BillingAccountList, BillingCatalog } from '@/api/accountBilling'

const mocks = vi.hoisted(() => ({
  getCatalog: vi.fn(),
  getBillingAccount: vi.fn(),
  listBillingAccounts: vi.fn(),
  updateBillingAccount: vi.fn(),
  updateBillingHistory: vi.fn(),
  createPlan: vi.fn(),
  updatePlan: vi.fn(),
  setPlanEnabled: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
}))

vi.mock('vue-router', async importOriginal => ({
  ...await importOriginal<typeof import('vue-router')>(),
  useRouter: () => ({ replace: vi.fn() }),
}))
vi.mock('@/api/accountBilling', () => ({
  ...mocks,
  syncBillingAccounts: vi.fn(),
  deletePlan: vi.fn(),
  createPayer: vi.fn(),
  updatePayer: vi.fn(),
  deletePayer: vi.fn(),
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess: mocks.showSuccess, showError: mocks.showError }),
}))

function mountView(component: Component) {
  return mount(component, {
    props: component === AccountBillingEditView ? { accountId: 42 } : {},
    global: {
      stubs: {
        AppLayout: { template: '<main><slot /></main>' },
        BaseDialog: {
          props: ['show'],
          template: '<section v-if="show"><slot /><slot name="footer" /></section>',
        },
      },
    },
  })
}

let wrapper: ReturnType<typeof mountView> | undefined
let catalog: BillingCatalog
let ledger: BillingAccountList

beforeEach(() => {
  vi.resetAllMocks()
  catalog = {
    plans: [{ id: 5, platform: 'OpenAI', name: 'Plus', price: 150, cost: 75.5, enabled: true }],
    payers: [{ id: 7, name: '代付甲' }],
  }
  ledger = {
    month: '2026-11',
    items: [{
      account_id: 42,
      account_name: '测试账号',
      platform: 'OpenAI',
      renewal_date: '2026-11-30',
      plan_id: null,
      plan_name: null,
      price: 100,
      cost: 60,
      payer_id: 7,
      payer_name: '代付甲',
      payment_status: 'paid',
      history: [
        { month: '2026-11', status: 'paid', amount: 90, cost: 65 },
        { month: '2026-10', status: 'paid', amount: 80, cost: 50 },
      ],
    }],
    summary: {
      paid_count: 1,
      paid_total_amount: 90,
      paid_total_cost: 65,
      paid_profit: 25,
      projected_total_amount: 90,
      projected_total_cost: 65,
      projected_profit: 25,
      unpaid_count: 0,
      due_soon_count: 0,
      payers: [{ payer_id: 7, payer_name: '代付甲', total: 65 }],
    },
  }
  mocks.getCatalog.mockResolvedValue(catalog)
  mocks.getBillingAccount.mockResolvedValue({
    today: '2026-11-25', account: ledger.items[0], owner_groups: [], linked_accounts: [], renewal_day: 30,
  })
  mocks.listBillingAccounts.mockResolvedValue(ledger)
  mocks.updateBillingAccount.mockResolvedValue(ledger.items[0])
  mocks.updateBillingHistory.mockResolvedValue(ledger.items[0])
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

async function click(text: string) {
  const button = wrapper!.findAll('button').find(button => button.text() === text)
  expect(button).toBeDefined()
  await button!.trigger('click')
}

describe('billing costs', () => {
  it('shows monthly paid snapshots and payer costs independently of table filters', async () => {
    wrapper = mountView(AccountBillingView)
    await flushPromises()
    const summary = wrapper.get('[data-testid="paid-summary"]')
    expect(summary.findAll('dd').map(value => value.text()))
      .toEqual(['1', '¥90.00', '¥65.00', '¥25.00'])
    expect(wrapper.text()).toContain('代付成本')
    expect(wrapper.get('[data-testid="payer-cost-summary"]').text()).toContain('¥65.00')
    expect(wrapper.find('[data-testid="projected-summary"]').exists()).toBe(false)
    await wrapper.get('[aria-label="按支付状态筛选"]').setValue('unpaid')
    expect(wrapper.get('tbody').text()).toContain('没有匹配的账号')
    expect(summary.findAll('dd').map(value => value.text()))
      .toEqual(['1', '¥90.00', '¥65.00', '¥25.00'])
    expect(wrapper.text()).not.toContain('同步仅添加尚未登记的账号')
    expect(wrapper.text()).not.toContain('API 按实际有效截止日期判断')
  })

  it('shows projections only for the current month with unpaid accounts and refreshes the selected history', async () => {
    Object.assign(ledger.summary, {
      unpaid_count: 1,
      projected_total_amount: 120,
      projected_total_cost: 135.25,
      projected_profit: -15.25,
    })
    const october = {
      month: '2026-10',
      items: [{ ...ledger.items[0]!, price: 80, cost: 50, payer_id: 9, payer_name: '历史代付者' }],
      summary: {
        ...ledger.summary,
        paid_total_amount: 80,
        paid_total_cost: 50,
        paid_profit: 30,
        payers: [{ payer_id: 9, payer_name: '历史代付者', total: 50 }],
      },
    }
    mocks.listBillingAccounts.mockImplementation(async (filters) => filters?.month ? october : ledger)
    wrapper = mountView(AccountBillingView)
    await flushPromises()

    const month = wrapper.get<HTMLInputElement>('input[type="month"]')
    const projected = wrapper.get('[data-testid="projected-summary"]').findAll('dd')
    expect(month.element.value).toBe('2026-11')
    expect(month.element.max).toBe('2026-11')
    expect(projected.map(value => value.text())).toEqual(['¥120.00', '¥135.25', '¥-15.25'])
    expect(projected[2]!.classes()).toContain('text-red-600')
    expect(mocks.listBillingAccounts).toHaveBeenLastCalledWith()

    await month.setValue('2026-10')
    await flushPromises()
    expect(mocks.listBillingAccounts).toHaveBeenLastCalledWith({ month: '2026-10' })
    expect(wrapper.get('[data-testid="paid-summary"]').findAll('dd').map(value => value.text()))
      .toEqual(['1', '¥80.00', '¥50.00', '¥30.00'])
    expect(wrapper.get('tbody').text()).toContain('¥50.00')
    expect(wrapper.get('[aria-label="按代付者筛选"]').text()).toContain('历史代付者')
    expect(wrapper.find('[data-testid="projected-summary"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('3 天内到期')
    expect(wrapper.get('tbody').text()).not.toContain('编辑')

    await click('刷新')
    await flushPromises()
    expect(mocks.listBillingAccounts).toHaveBeenLastCalledWith({ month: '2026-10' })
    await click('支付记录')
    const historyMonth = wrapper.get<HTMLInputElement>('form input[type="month"]')
    expect(historyMonth.element.value).toBe('2026-10')
    expect(historyMonth.element.max).toBe('2026-11')

    await click('返回本月')
    await flushPromises()
    expect(mocks.listBillingAccounts).toHaveBeenLastCalledWith()
    expect(month.element.value).toBe('2026-11')
    expect(wrapper.find('[data-testid="projected-summary"]').exists()).toBe(true)
  })

  it('shows a historical empty state and rejects a future month', async () => {
    mocks.listBillingAccounts.mockResolvedValueOnce(ledger).mockResolvedValueOnce({
      month: '2026-09', items: [], summary: { ...ledger.summary, payers: [] },
    })
    wrapper = mountView(AccountBillingView)
    await flushPromises()
    const month = wrapper.get<HTMLInputElement>('input[type="month"]')
    await month.setValue('2026-12')
    expect(mocks.listBillingAccounts).toHaveBeenCalledTimes(1)
    expect(mocks.showError).toHaveBeenCalled()
    expect(month.element.value).toBe('2026-11')

    await month.setValue('2026-09')
    await flushPromises()
    expect(wrapper.get('tbody').text()).toContain('该月份暂无账单记录')
  })

  it('shows negative profit and zero totals without clamping them', async () => {
    Object.assign(ledger.summary, { paid_total_amount: 0, paid_total_cost: 65, paid_profit: -65 })
    wrapper = mountView(AccountBillingView)
    await flushPromises()
    const values = wrapper.get('[data-testid="paid-summary"]').findAll('dd')
    expect(values[1]!.text()).toBe('¥0.00')
    expect(values[3]!.text()).toBe('¥-65.00')
    expect(values[3]!.classes()).toContain('text-red-600')
  })

  it('copies both plan prices into an account and saves the chosen cost', async () => {
    wrapper = mountView(AccountBillingEditView)
    await flushPromises()
    await wrapper.get('[data-testid="billing-plan"]').setValue(5)
    const inputs = wrapper.findAll('#account-billing-edit input[type="number"]')
    expect((inputs[0]!.element as HTMLInputElement).value).toBe('150')
    expect((inputs[1]!.element as HTMLInputElement).value).toBe('75.5')
    await inputs[1]!.setValue('70.25')
    await wrapper.get('#account-billing-edit').trigger('submit')
    await flushPromises()
    expect(mocks.updateBillingAccount).toHaveBeenCalledWith(42, expect.objectContaining({
      plan_id: 5, price: 150, cost: 70.25,
    }))
  })

  it('allows a zero account cost and rejects a negative cost', async () => {
    wrapper = mountView(AccountBillingEditView)
    await flushPromises()
    const cost = wrapper.findAll('#account-billing-edit input[type="number"]')[1]!
    await cost.setValue('-1')
    await wrapper.get('#account-billing-edit').trigger('submit')
    expect(mocks.updateBillingAccount).not.toHaveBeenCalled()
    await cost.setValue('0')
    await wrapper.get('#account-billing-edit').trigger('submit')
    await flushPromises()
    expect(mocks.updateBillingAccount).toHaveBeenCalledWith(42, expect.objectContaining({ cost: 0 }))
  })

  it('edits historical amounts and costs using their month snapshots', async () => {
    wrapper = mountView(AccountBillingView)
    await flushPromises()
    await click('支付记录')
    const historyForm = wrapper.get('form')
    let inputs = historyForm.findAll('input[type="number"]')
    expect((inputs[0]!.element as HTMLInputElement).value).toBe('90')
    expect((inputs[1]!.element as HTMLInputElement).value).toBe('65')
    await historyForm.get('input[type="month"]').setValue('2026-10')
    inputs = historyForm.findAll('input[type="number"]')
    expect((inputs[0]!.element as HTMLInputElement).value).toBe('80')
    expect((inputs[1]!.element as HTMLInputElement).value).toBe('50')
    await inputs[1]!.setValue('52.25')
    await historyForm.trigger('submit')
    await flushPromises()
    expect(mocks.updateBillingHistory).toHaveBeenCalledWith(42, '2026-10', {
      status: 'paid', amount: 80, cost: 52.25,
    })
  })

  it('creates plans with a separate CNY cost', async () => {
    wrapper = mountView(BillingCatalogView)
    await flushPromises()
    expect(wrapper.get('tbody').text()).toContain('¥75.50')
    await click('新增套餐')
    const form = wrapper.get('#billing-catalog-form')
    const inputs = form.findAll('input')
    await inputs[0]!.setValue('Claude')
    await inputs[1]!.setValue('Pro')
    await inputs[2]!.setValue('150')
    await inputs[3]!.setValue('98.25')
    await form.trigger('submit')
    await flushPromises()
    expect(mocks.createPlan).toHaveBeenCalledWith({ platform: 'Claude', name: 'Pro', price: 150, cost: 98.25, enabled: true })
  })

  it('preserves an existing plan cost when editing and permits a zero cost', async () => {
    wrapper = mountView(BillingCatalogView)
    await flushPromises()
    await click('编辑')
    const form = wrapper.get('#billing-catalog-form')
    expect(form.find('[role="switch"]').exists()).toBe(false)
    const cost = form.findAll('input[type="number"]')[1]!
    expect((cost.element as HTMLInputElement).value).toBe('75.5')
    await cost.setValue('-1')
    await form.trigger('submit')
    expect(mocks.updatePlan).not.toHaveBeenCalled()
    await cost.setValue('0')
    await form.trigger('submit')
    await flushPromises()
    expect(mocks.updatePlan).toHaveBeenCalledWith(5, { platform: 'OpenAI', name: 'Plus', cost: 0, price: 150 })
  })

  it('switches plan availability from its row and keeps the saved state on failure', async () => {
    const plan = catalog.plans[0]!
    mocks.setPlanEnabled
      .mockResolvedValueOnce({ ...plan, enabled: false })
      .mockRejectedValueOnce(new Error('保存失败'))
      .mockResolvedValueOnce({ ...plan, enabled: true })
    wrapper = mountView(BillingCatalogView)
    await flushPromises()
    const toggle = wrapper.get('tbody [role="switch"]')
    expect(toggle.attributes('aria-checked')).toBe('true')
    await toggle.trigger('click')
    await flushPromises()
    expect(mocks.setPlanEnabled).toHaveBeenLastCalledWith(5, false)
    expect(toggle.attributes('aria-checked')).toBe('false')
    await toggle.trigger('click')
    await flushPromises()
    expect(mocks.showError).toHaveBeenCalledWith('保存失败')
    expect(toggle.attributes('aria-checked')).toBe('false')
    await toggle.trigger('click')
    await flushPromises()
    expect(mocks.setPlanEnabled).toHaveBeenLastCalledWith(5, true)
    expect(toggle.attributes('aria-checked')).toBe('true')
  })
})
