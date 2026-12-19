// Run with Playwright on NODE_PATH and a local, assembled site.
const {chromium} = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const {pathToFileURL} = require('node:url');
const base = 'http://127.0.0.1:' + (process.env.PORT || '4173') + '/';
const dest = 'build/omarchy-qa/';
fs.mkdirSync(dest, {recursive:true});

async function checkFilm(page, lang, phone) {
  const link = page.locator('#om-film');
  const video = page.locator('#player video');
  const other = lang === 'ru' ? 'en' : 'ru';
  const path = language => 'assets/omarchy/demo-' + language + '.mp4';
  const ready = (src, paused, at) => page.waitForFunction(({src,paused,at}) => {
    const v = document.querySelector('video');
    return v.currentSrc.endsWith(src) && v.readyState >= 2 && v.videoWidth === 1920 &&
      !v.seeking && v.paused === paused && v.currentTime >= at;
  }, {src,paused,at});
  const close = async () => {
    if (phone) await page.locator('#close').tap();
    else await page.keyboard.press('Escape');
    await page.waitForFunction(() => !document.querySelector('video').hasAttribute('src'));
    assert(await video.evaluate(v => v.paused));
  };
  assert.equal(await link.getAttribute('href'),path(lang));
  if (phone) await link.tap();
  else await link.press('Enter');
  await ready(path(lang),false,.1);
  assert.equal(await video.evaluate(v => v.duration),60);
  assert.equal(await page.locator('#video-title').textContent(),lang === 'ru' ? 'Обзор плагина' : 'Plugin tour');
  assert(await page.locator('#player').evaluate(d => d.scrollWidth === d.clientWidth && d.scrollHeight <= d.clientHeight + 1));
  const chapters = page.locator('#chapters');
  assert(await chapters.isVisible());
  assert.equal(await chapters.locator('option:enabled').count(),14);
  await chapters.selectOption('12');
  await ready(path(lang),false,12);
  await video.evaluate(v => {
    v.pause();
    v.textTracks[0].mode = 'showing';
  });
  await chapters.selectOption('19');
  await ready(path(lang),true,18.99);
  await page.waitForFunction(() => document.querySelector('video').textTracks[0].cues?.length === 22);
  await page.locator('[data-voice=' + other + ']').click();
  await ready(path(other),true,18.99);
  assert(Math.abs((await video.evaluate(v => v.currentTime)) - 19) < .02);
  assert.equal(await chapters.getAttribute('lang'),other);
  await page.waitForFunction(language => {
    const track = document.querySelector('video').textTracks[0];
    return track.language === language && track.mode === 'showing' && track.cues?.length === 22 &&
      track.activeCues?.[0]?.text.startsWith(language === 'en' ? 'Transparency on.' : 'Включаю прозрачность.');
  }, other);
  await chapters.selectOption('42');
  await ready(path(other),true,41.99);
  await video.evaluate(v => v.play());
  await page.locator('[data-voice=' + lang + ']').click();
  await ready(path(lang),false,42);
  await close();
  await page.locator('#demo').click();
  await ready('assets/demo-' + lang + '.mp4',false,.01);
  assert.equal(await page.locator('#video-title').textContent(),'Auricle 2');
  assert(await chapters.isHidden());
  assert(await video.evaluate(v => v.currentTime < 5));
  await close();
}

async function check(browser, width) {
  const phone = width < 600;
  const ctx = await browser.newContext({viewport:{width, height:phone ? 850 : 960}, hasTouch:phone,
    permissions:['clipboard-write','clipboard-read'], reducedMotion:'reduce'});
  const page = await ctx.newPage();
  page.setDefaultTimeout(6000);
  const errors = [];
  const media = [];
  page.on('request', request => { if (/\.mp4$/.test(request.url())) media.push(request.url()); });
  page.on('pageerror', err => errors.push(err.message));
  page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()); });
  page.on('response', response => { if (response.status() >= 400) errors.push(response.url()); });
  await page.goto(base);
  await page.locator('.om-link[href="#omarchy"]').click();
  await page.waitForURL(base + '#omarchy');
  const panel = page.locator('.om-preview img');
  async function verifyImage(name) {
    await panel.evaluate(img => img.decode());
    assert.ok((await panel.evaluate(img => img.currentSrc)).endsWith(name + (phone ? '-mobile' : '') + '.webp'));
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
  }
  await verifyImage('ru-tokyo-night-anc');
  await page.locator('#om-film img').evaluate(img => img.decode());
  await page.evaluate(() => document.fonts.ready);
  const capture = name => page.locator('#omarchy').screenshot({path:dest + name + '-' + width + '.png'});
  await capture('site');
  if (width === 1280 || width === 390) {
    await page.evaluate(() => window.scrollTo(0,0));
    await page.screenshot({path:dest + 'full-' + width + '.png', fullPage:true});
  }
  assert.deepEqual(media, []);
  if (width === 1280) await checkFilm(page,'ru',phone);
  const transparent = page.locator('[data-mode=transparency]');
  if (phone) await transparent.tap();
  else { await transparent.focus(); await page.keyboard.press('Space'); }
  await verifyImage('ru-tokyo-night-transparency');
  await page.locator('[data-theme=catppuccin-latte]').click();
  await verifyImage('ru-catppuccin-latte-transparency');
  await page.locator('#language').click();
  await verifyImage('en-catppuccin-latte-transparency');
  await capture('english');
  if (width === 390) await checkFilm(page,'en',phone);
  await page.locator('a[href="#omarchy-install"]').click();
  assert(await page.locator('#omarchy-install').evaluate(d => d.open));
  for (const kind of ['x86_64','aarch64','plugin']) {
    await page.locator('[data-bundle=' + kind + ']').click();
    const download = page.locator('#om-download');
    const href = await download.getAttribute('href');
    assert.equal(href, 'downloads/auricle-omarchy-' + kind + '.tar.gz');
    assert.equal((await page.request.head(base + href)).status(), 200);
    const button = page.locator('#omarchy-install .terminal button');
    await button.click();
    await page.getByText('Copied', {exact:true}).waitFor();
    const command = await page.evaluate(() => navigator.clipboard.readText());
    assert.equal(command, await page.locator('#omarchy-install code').textContent());
    assert.ok(command.includes(href.slice('downloads/'.length)));
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
  }
  await page.locator('a[href="#om-guide"]').click();
  assert(await page.locator('#om-guide').evaluate(d => d.open));
  await capture('installation');
  assert.deepEqual(errors, []);
  await ctx.close();
  console.log(width, 'ok');
}

(async () => {
  const browser = await chromium.launch({args:['--disable-gpu']});
  try {
    for (const width of [360,390,768,1280,1920]) await check(browser,width);
    const p = await browser.newPage({javaScriptEnabled:false,viewport:{width:390,height:844}});
    await p.goto(base + '#omarchy');
    await p.locator('.om-preview img').evaluate(img => img.decode());
    assert(await p.locator('.om-preview img').isVisible());
    assert(await p.locator('.om-demo').isHidden());
    assert.equal(await p.locator('#om-film').getAttribute('href'),'assets/omarchy/demo-ru.mp4');
    assert(await p.locator('#om-film').isVisible());
    console.log('No JavaScript ok');
    const local = await browser.newPage({reducedMotion:'reduce'});
    await local.goto(pathToFileURL('site/index.html').href + '#om-film');
    await checkFilm(local,'ru',false);
    console.log('Offline player ok');
  } finally { await browser.close(); }
})().catch(error => {console.error(error); process.exitCode = 1;});
