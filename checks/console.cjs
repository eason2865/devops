const { chromium } = require('playwright')
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')

async function check() {
  const browser = await chromium.launch({ channel:'chrome', headless:true })
  try {
    const page = await browser.newPage()
    page.setDefaultTimeout(8000)
    await page.goto('http://127.0.0.1:18180/')
    const token = (await fs.readFile(path.join(__dirname,'../.local/secrets/developer'),'utf8')).trim()
    const field = page.locator('input[name=token]')
    await field.fill(token)
    await page.getByRole('button',{name:'登录',exact:true}).click()
    const logout = page.getByRole('button',{name:'退出登录'})
    await logout.waitFor()
    assert.equal(await page.getByLabel('切换演示账号').count(),0)
    assert.equal(await page.evaluate(v=>[localStorage,sessionStorage].some(s=>JSON.stringify(s).includes(v)),token),false)
    await page.reload()
    await logout.click()
    await field.waitFor()
    assert.equal(await field.inputValue(),'')
    assert.equal((await page.request.get('http://127.0.0.1:18180/api/me')).status(),401)
    console.log('PASS console login, reload, logout')
  } finally { await browser.close() }
}
check().catch(error=>{console.error(error.message);process.exitCode=1})
