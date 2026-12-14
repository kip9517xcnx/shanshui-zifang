import React from 'react'
import { createRoot } from 'react-dom/client'
import { flushSync } from 'react-dom'
import { RouteEditor } from '../src/components/RouteEditor'
import '../src/crystal.css'

export async function run() {
  const root = createRoot(document.getElementById('root'))
  const preview = [], saves = []
  const servers = [{ id: 's', name: '出口', host: 'exit.test', port: 22 }]
  const localHop = { kind: 'server', id: 's' }
  const route = { id: 'a', name: '办公链路', hops: [localHop] }
  const draw = (data = servers) => flushSync(() => root.render(
    <RouteEditor route={route} routes={[route]} servers={data} proxies={[]}
      onPreview={hops => new Promise((resolve, reject) => preview.push({ hops, resolve, reject }))}
      onSave={async value => new Promise(resolve => saves.push({ value, resolve }))} onClose={() => {}} />,
  ))
  const button = label => [...document.querySelectorAll('button')].find(b => b.textContent.trim() === label)
  const assert = (condition, message) => { if (!condition) throw new Error(message) }
  const tick = () => new Promise(resolve => setTimeout(resolve, 20))
  const click = async label => { flushSync(() => button(label).click()); await tick() }
  const save = () => button('保存链路')
  const current = () => document.querySelector('.route-preview').textContent
  const success = (index, title) => preview[index].resolve({ expanded: [{ ...localHop, index: 0, name: title }] })
  draw([])
  assert(save().disabled, 'initial preview missing')
  draw()
  await click('添加服务器')
  assert(preview[1].hops[1].id === 's', 'first available server could not be selected')
  await click('添加 Tor')
  success(2, '最新预览')
  await tick()
  preview[1].reject(Error('上一个预览失败'))
  success(0, '旧链路')
  await tick()
  assert(!save().disabled && current().includes('最新预览') && !current().includes('旧链路'), 'out-of-order preview overwrote the current route')
  await click('添加 Tor')
  assert(save().disabled && !current().includes('最新预览'), 'editing kept the old path visible or allowed a stale save')
  await click('保存链路')
  assert(!saves.length, 'saved without valid preview')
  preview[3].reject(Error('请求超时'))
  await tick()
  assert(save().disabled && current().includes('请求超时'), 'failed preview enabled save')
  await click('重新预览')
  preview[4].resolve({ expanded: [{ ...localHop, index: 0, inserted: true, originRouteId: 'a' }] })
  await tick()
  assert(save().disabled && current().includes('循环'), 'preview accepted an entry into its own route')
  draw([{ ...servers[0], id: 'replacement' }])
  await click('添加服务器')
  assert(preview[5].hops.at(-1).id === 'replacement', 'deleted server was still the active target')
  success(5, '更新后')
  await tick()
  await click('保存链路')
  assert(saves.length === 1 && saves[0].value.hops.at(-1).id === 'replacement' && document.querySelector('.route-name-field input').matches(':disabled'), 'incorrect save or controls still active')
  saves[0].resolve()
  await tick()
  root.unmount()
  return ['deferred and reordered preview responses', 'preview failure, retry and cycle detection', 'added and deleted server selection, saving lock']
}
