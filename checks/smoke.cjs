// Run against a dedicated LOCAL_DEMO database. Creates one unique project per run.
const { chromium } = require('playwright')
const assert = require('node:assert/strict')
const { readFile } = require('node:fs/promises')
const { createHash } = require('node:crypto')
async function main() {
  const browser = await chromium.launch({ channel: 'chrome', headless: true })
  const page = await browser.newPage({ viewport: { width: 1280, height: 850 } })
  const errors = []
  page.on('pageerror', (e) => errors.push(String(e)))
  page.setDefaultTimeout(6000)
  const click = (name) =>
    page.getByRole('button', { name, exact: true }).click()
  const pick = async (name) => {
    await page.getByPlaceholder('搜索已有账号').fill(name)
    await page.getByRole('radio', { name: new RegExp(name) }).check()
  }
  const switchTo = (id) => page.getByLabel('切换演示账号').selectOption(id)
  const slug = 'sample-' + Date.now()
  const project = () =>
    page.locator('main a.project').filter({ hasText: slug }).click()
  try {
    await page.goto('http://127.0.0.1:5173/')
    await page.getByRole('button', { name: /平台管理员/ }).click()
    await click('新建项目')
    await page.getByPlaceholder('例如 支付服务').fill('示例站点')
    await page.getByPlaceholder('payment-service').fill(slug)
    await pick('林澈')
    await click('创建项目')
    await page.getByText(/已创建「示例站点/).waitFor()
    await switchTo('2')
    await project()
    await page.getByRole('link', { name: '项目成员' }).click()
    await click('添加成员')
    await pick('周宁')
    await page.getByRole('checkbox', { name: '开发者' }).check()
    await click('保存')
    await page.getByRole('button', { name: /修改周宁/ }).waitFor()
    await switchTo('3')
    await project()
    await click('运行构建')
    await click('确认运行')
    await page.locator('summary').filter({ hasText: '成功' }).first().click()
    const link = page.getByText('下载 ZIP').first()
    await link.waitFor()
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      link.click(),
    ])
    const data = await readFile(await download.path())
    assert.equal(data.subarray(0, 2).toString(), 'PK')
    const digest = createHash('sha256').update(data).digest('hex')
    assert.ok((await page.locator('body').innerText()).includes(digest))
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 850 })
      if (process.env.PREVIEW_DIR)
        await page.screenshot({
          path: process.env.PREVIEW_DIR + '/build-' + width + '.png',
        })
      assert.ok(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
        'page overflows at ' + width,
      )
    }
    await page.setViewportSize({ width: 1280, height: 850 })
    await click('重跑构建')
    await page.getByLabel('操作理由').fill('复核可重复构建')
    await click('确认重跑')
    const latest = page.locator('details').first()
    await latest
      .locator('summary')
      .filter({ hasText: '重跑自' })
      .filter({ hasText: '成功' })
      .waitFor()
    if (!(await latest.evaluate((e) => e.open)))
      await latest.locator('summary').click()
    assert.ok((await latest.innerText()).includes(digest))
    const archive = await latest.getByText('下载 ZIP').getAttribute('href')
    const history = page.url()
    await switchTo('2')
    await project()
    await page.getByRole('link', { name: '项目成员' }).click()
    await page.getByRole('button', { name: /移除周宁/ }).click()
    await click('确认移除')
    await page
      .getByRole('button', { name: /移除周宁/ })
      .waitFor({ state: 'detached' })
    await switchTo('3')
    await page.locator('footer strong').filter({hasText:/周宁/}).waitFor()
    await page.goto(history)
    await page.getByText('项目不可访问', { exact: true }).waitFor()
    assert.equal(
      (await page.request.get(new URL(archive, history).href)).status(),
      404,
    )
    assert.deepEqual(errors, [])
    console.log('OK', slug, digest)
  } catch (e) {
    console.error(await page.locator('body').innerText(), errors)
    throw e
  } finally {
    await browser.close()
  }
}
main().catch((e) => {
  console.error(e)
  process.exitCode = 1
})
