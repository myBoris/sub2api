import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { DockerHubUpdateInfo } from '@/api/admin/system'
import VersionBadge from '../VersionBadge.vue'

const { appStore, performUpdate } = vi.hoisted(() => ({
  appStore: {
    currentVersion: '0.2.32', latestVersion: '0.2.40', hasUpdate: true, buildType: 'release',
    versionLoading: false, officialVersionWarning: '',
    releaseInfo: { html_url: 'https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.40' },
    dockerHubUpdate: null as DockerHubUpdateInfo | null,
    fetchVersion: vi.fn(), clearVersionCache: vi.fn()
  },
  performUpdate: vi.fn()
}))
vi.mock('@/stores', () => ({ useAuthStore: () => ({ isAdmin: true }), useAppStore: () => appStore }))
vi.mock('@/api/admin/system', () => ({
  performUpdate, restartService: vi.fn(), getRollbackVersions: vi.fn(), rollback: vi.fn()
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copied: false, copyToClipboard: vi.fn() }) }))
enableAutoUnmount(afterEach)

beforeEach(() => {
  vi.clearAllMocks()
  appStore.buildType = 'release'
  appStore.officialVersionWarning = ''
  appStore.dockerHubUpdate = {
    current_version: '0.2.32', latest_version: '0.2.33', has_update: true,
    repository: 'ancodej/sub2api', tag: '0.2.33', digest: 'sha256:abc',
    revision: 'custom', current_revision: 'old', published_at: '', supported: true, cached: false
  }
  performUpdate.mockResolvedValue({ need_restart: true })
})

async function openBadge() {
  const wrapper = mount(VersionBadge)
  await wrapper.get('button').trigger('click')
  await flushPromises()
  return wrapper
}

describe('VersionBadge update sources', () => {
  it('keeps the official version and changelog separate from the custom update button', async () => {
    const wrapper = await openBadge()
    const official = wrapper.get('[data-testid="official-version"]')
    expect(official.text()).toContain('version.officialVersion')
    expect(official.text()).toContain('v0.2.40')
    expect(official.get('a').attributes('href')).toBe(appStore.releaseInfo.html_url)
    expect(official.findAll('button').some(button => button.text().includes('version.updateNow'))).toBe(false)
    const custom = wrapper.get('[data-testid="custom-version"]')
    expect(custom.text()).toContain('v0.2.33')
    await custom.findAll('button').find(button => button.text().includes('version.updateNow'))!.trigger('click')
    await flushPromises()
    expect(performUpdate).toHaveBeenCalledOnce()
    expect(appStore.clearVersionCache).toHaveBeenCalledOnce()
    expect(custom.text()).toContain('version.restartNow')
  })

  it('does not offer an official update when the custom image is current', async () => {
    appStore.dockerHubUpdate!.has_update = false
    const wrapper = await openBadge()
    expect(wrapper.get('[data-testid="official-version"]').text()).toContain('version.updateAvailable')
    expect(wrapper.get('[data-testid="custom-version"]').text()).toContain('version.upToDate')
    expect(wrapper.findAll('button').some(button => button.text().includes('version.updateNow'))).toBe(false)
  })

  it('shows a failed custom check without treating it as up to date or falling back to official', async () => {
    appStore.dockerHubUpdate!.warning = 'registry unavailable'
    appStore.dockerHubUpdate!.has_update = false
    const wrapper = await openBadge()
    const custom = wrapper.get('[data-testid="custom-version"]')
    expect(custom.text()).toContain('registry unavailable')
    expect(custom.text()).not.toContain('version.upToDate')
    expect(custom.findAll('button').some(button => button.text().includes('version.updateNow'))).toBe(false)
    expect(wrapper.get('[data-testid="official-version"] a').attributes('href')).toBe(appStore.releaseInfo.html_url)
  })

  it('does not enable replacement when custom metadata is missing or the build is unsupported', async () => {
    appStore.dockerHubUpdate = null
    const missing = await openBadge()
    expect(missing.text()).toContain('version.customUnavailable')
    expect(missing.findAll('button').some(button => button.text().includes('version.updateNow'))).toBe(false)
    missing.unmount()
    appStore.buildType = 'source'
    const source = await openBadge()
    expect(source.text()).toContain('version.customSourceHint')
    expect(source.findAll('button').some(button => button.text().includes('version.updateNow'))).toBe(false)
  })

  it('retains the custom update when the official check fails', async () => {
    appStore.officialVersionWarning = 'GitHub rate limited'
    const wrapper = await openBadge()
    expect(wrapper.get('[data-testid="official-version"]').text()).toContain('version.checkingFailed')
    expect(wrapper.get('[data-testid="custom-version"]').text()).toContain('version.updateNow')
  })
})
