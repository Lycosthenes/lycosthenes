import { createApp, nextTick } from 'vue'
import { it, expect, vi } from 'vitest'
import { api, type AdminContributor } from '../../../api/client'
import ContributorMergeDialog from '../ContributorMergeDialog.vue'

it('requires a current preview and the source prefix before committing', async () => {
  const row = (user_id: string) => ({ user_id, nickname:'同名', trust_level:1 } as AdminContributor)
  const source = row('source012345'), target = row('target54321')
  const plan = { source_id:source.user_id, target_id:target.user_id, counts:{留言:3}, reputation:6, revision:'rev' }
  const preview = vi.spyOn(api.admin, 'previewContributorMerge').mockResolvedValue(plan)
  const merge = vi.spyOn(api.admin, 'mergeContributors').mockResolvedValue(plan)
  const root = document.createElement('div')
  const app = createApp(ContributorMergeDialog, {source,users:[source,target]})
  app.mount(root)
  try {
    const select = root.querySelector('select')!
    select.value = target.user_id
    select.dispatchEvent(new Event('change'))
    await nextTick()
    root.querySelectorAll('button')[1]!.click()
    await vi.waitFor(() => expect(root.textContent).toContain('合并后信誉'))
    expect(preview).toHaveBeenCalledWith(source.user_id,target.user_id)
    const submit = root.querySelectorAll('button')[1]!
    expect(submit.disabled).toBe(true)
    expect(merge).not.toHaveBeenCalled()
    const field = root.querySelector('input')!
    field.value = source.user_id.slice(0,8)
    field.dispatchEvent(new Event('input'))
    await nextTick()
    submit.click()
    expect(merge).toHaveBeenCalledWith(plan)
  } finally { app.unmount() }
})
