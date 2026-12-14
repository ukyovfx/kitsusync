// Chromium acceptance for the handoff wiring editors. Started by
// TestHandoffBrowserAcceptance; needs HANDOFF_TEST_URL (the Production
// handoff page), HANDOFF_BOT_URL (the studio wiring page) and
// HANDOFF_SCREENSHOTS_DIR. Playwright resolves from NODE_PATH or the
// project, and PLAYWRIGHT_MODULE_PATH overrides it for local runs.
//
// The wiring has two editors: the studio-common routes live on the
// connection settings wiring page, and the Production page carries only its
// overrides (with inheritance) and the no-assignee handling. Both pages show
// read-only chips until the page-level 「配線を編集」 button switches them
// into edit mode, where a destination <select> plus an add button fills the
// hidden target checkboxes. A Task Type is never its own target.
const path = require('path');
const fs = require('fs');

let playwright;
try {
  playwright = require(process.env.PLAYWRIGHT_MODULE_PATH || 'playwright');
} catch (error) {
  playwright = require(process.env.PLAYWRIGHT_MODULE_PATH || 'playwright-core');
}
const { chromium } = playwright;

const url = process.env.HANDOFF_TEST_URL;
const botUrl = process.env.HANDOFF_BOT_URL;
const outDir = process.env.HANDOFF_SCREENSHOTS_DIR;
if (!url || !botUrl || !outDir) {
  console.error('HANDOFF_TEST_URL, HANDOFF_BOT_URL and HANDOFF_SCREENSHOTS_DIR are required');
  process.exit(1);
}
fs.mkdirSync(outDir, { recursive: true });

const shot = name => path.join(outDir, name);

(async () => {
  const browser = await chromium.launch();
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  const page = await context.newPage();
  const fail = message => { throw new Error(message); };
  const noHorizontalScroll = async label => {
    const doc = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth }));
    console.log(`${label} document ${doc.scroll}/${doc.client}`);
    if (doc.scroll > doc.client + 1) fail(`${label} page scrolls horizontally: ${doc.scroll} > ${doc.client}`);
  };
  // The target checkboxes sit in a display:none block; isChecked reads them
  // without needing them visible.
  const checked = async (row, name, value) => row.locator(`input[name="${name}"][value="${value}"]`).isChecked();
  const studioFormOf = () => page.locator('form[data-route-editor-root]').filter({ has: page.locator('input[name="action"][value="save_studio_routes"]') });
  const studioRow = (form, id) => form.locator(`[data-route-item="${id}"]`);
  const chipText = async (form, id) => (await studioRow(form, id).locator('[data-route-chips]').innerText()).trim();

  // --- Studio-common editor on the wiring page ---
  await page.goto(botUrl, { waitUntil: 'networkidle' });
  const studioForm = studioFormOf();
  if (await studioForm.count() !== 1) fail(`expected exactly one studio routes form, got ${await studioForm.count()}`);
  if (await studioForm.locator('section#studio-routes').count() !== 1) fail('studio routes section is missing');
  await noHorizontalScroll('bot');

  // Seeded wiring renders as seeded (stored checkboxes and chips), and no
  // row offers its own Task Type as a target.
  if (!(await checked(studioRow(studioForm, 'tt-render'), 'st_notify_tt-render', 'tt-comp'))) fail('studio Rendering -> Compositing checkbox is not checked');
  if (await checked(studioRow(studioForm, 'tt-render'), 'st_notify_tt-render', 'tt-anim')) fail('studio Rendering -> Animation checkbox should start unchecked');
  if (!(await checked(studioRow(studioForm, 'tt-lay'), 'st_notify_tt-lay', 'tt-anim'))) fail('studio Layout -> Animation checkbox is not checked');
  if (!(await checked(studioRow(studioForm, 'tt-lay'), 'st_notify_tt-lay', 'tt-light'))) fail('studio Layout -> Lighting checkbox is not checked');
  if (await page.locator('input[name="st_notify_tt-render"][value="tt-render"]').count() !== 0) fail('studio Rendering offers itself as a target');
  const seededChips = await chipText(studioForm, 'tt-render');
  console.log(`studio Rendering chips: "${seededChips}"`);
  if (!seededChips.includes('Compositing')) fail(`studio Rendering chips do not show Compositing: "${seededChips}"`);
  const seededLayChips = await chipText(studioForm, 'tt-lay');
  if (!seededLayChips.includes('Animation') || !seededLayChips.includes('Lighting')) fail(`studio Layout chips do not show Animation and Lighting: "${seededLayChips}"`);
  // Normal mode is read-only: the row editor stays hidden until edit mode.
  if (!(await studioRow(studioForm, 'tt-render').locator('[data-route-editor]').evaluate(el => el.hidden))) fail('studio editor is visible before edit mode');
  await page.screenshot({ path: shot('01_studio_editor_seeded.png'), fullPage: true });

  // Edit the studio layer: enter edit mode, add Animation to the Rendering
  // route, save, and wait for the saved redirect.
  await studioForm.locator('[data-route-edit-start]').click();
  const renderItem = studioRow(studioForm, 'tt-render');
  if (await renderItem.locator('[data-route-editor]').evaluate(el => el.hidden)) fail('studio editor did not open in edit mode');
  await renderItem.locator('[data-route-add-select]').selectOption('tt-anim');
  await renderItem.locator('[data-route-add]').click();
  if (!(await checked(renderItem, 'st_notify_tt-render', 'tt-anim'))) fail('adding Animation did not check the Rendering -> Animation target');
  if (!(await chipText(studioForm, 'tt-render')).includes('Animation')) fail('adding Animation did not show an Animation chip');
  const studioSaved = page.waitForURL(u => u.pathname === '/bot/admin/bot/wiring' && u.searchParams.get('msg') === 'saved', { waitUntil: 'load', timeout: 15000 });
  await studioForm.locator('button[type="submit"]').click();
  await studioSaved;

  // --- Production overrides on the handoff page ---
  await page.goto(url, { waitUntil: 'networkidle' });
  const handoffForm = page.locator('form[data-handoff-override-root]');
  if (await handoffForm.count() !== 1) fail(`expected exactly one handoff form, got ${await handoffForm.count()}`);
  const headings = (await handoffForm.locator('section.flat-section > h2').allTextContents()).map(text => text.trim());
  console.log(`handoff headings: ${JSON.stringify(headings)}`);
  for (const want of ['この製作の上書き', '担当者なしの扱い']) {
    if (!headings.includes(want)) fail(`missing section heading "${want}": ${JSON.stringify(headings)}`);
  }
  if (await page.locator('input[name^="st_notify_"]').count() !== 0) fail('the production page still carries the studio editor inputs');
  await noHorizontalScroll('handoff');

  const overrideRow = id => handoffForm.locator(`[data-ov-row="${id}"]`);
  const modeOf = id => overrideRow(id).locator(`select[name="ov_mode_${id}"]`).inputValue();

  // Seeded overrides render as seeded: Rendering is "no handoff" here,
  // Layout inherits the studio wiring.
  if ((await modeOf('tt-render')) !== 'none') fail(`override Rendering mode should be "none", got "${await modeOf('tt-render')}"`);
  const renderHelp = (await overrideRow('tt-render').locator('[data-handoff-summary="none"]').textContent()).trim();
  console.log(`override Rendering inherited summary: "${renderHelp}"`);
  if (!renderHelp.includes('継承') || !renderHelp.includes('Compositing')) fail(`override Rendering does not show the inherited wiring: "${renderHelp}"`);
  if ((await modeOf('tt-lay')) !== 'inherit') fail('override Layout mode should start as "inherit"');
  const layInherit = (await overrideRow('tt-lay').locator('[data-handoff-summary="inherit"]').textContent()).trim();
  if (!layInherit.includes('Animation') || !layInherit.includes('Lighting')) fail(`override Layout does not show the inherited wiring: "${layInherit}"`);
  // Normal mode is read-only: target editors and the no-assignee select stay hidden.
  if (!(await overrideRow('tt-lay').locator('[data-ov-editor]').evaluate(el => el.hidden))) fail('override editor is visible before edit mode');
  if (await page.locator('select[name="no_assignee"]').isVisible()) fail('no-assignee select should start hidden');
  if (await page.locator('input[name="ov_notify_tt-lay"][value="tt-lay"]').count() !== 0) fail('override Layout offers itself as a target');
  await page.screenshot({ path: shot('02_overrides_seeded.png'), fullPage: true });

  // Edit the override layer: Layout gets a Production-only override to
  // Compositing. Save and wait for the saved redirect.
  await handoffForm.locator('[data-route-edit-start]').click();
  if (!(await page.locator('select[name="no_assignee"]').isVisible())) fail('no-assignee select did not appear in edit mode');
  await overrideRow('tt-lay').locator('[data-ov-add-select]').selectOption('tt-comp');
  await overrideRow('tt-lay').locator('[data-ov-add]').click();
  if ((await modeOf('tt-lay')) !== 'custom') fail('adding a destination did not switch Layout to "custom"');
  if (!(await checked(overrideRow('tt-lay'), 'ov_notify_tt-lay', 'tt-comp'))) fail('override Layout -> Compositing is not checked after add');
  const savedNavigation = page.waitForURL(u => u.pathname === '/bot/admin/handoff' && u.searchParams.get('msg') === 'saved', { waitUntil: 'load', timeout: 15000 });
  await handoffForm.locator('button[type="submit"]').click();
  await savedNavigation;
  const notice = (await page.locator('.notice').first().innerText()).trim();
  console.log(`save notice: "${notice}"`);
  if (!notice.includes('設定を保存しました')) fail(`save did not confirm: "${notice}"`);

  // Reload both pages from storage: both edits persisted, the untouched
  // studio Layout route survived the whole-replace save, and the
  // Rendering override is still "none".
  await page.goto(botUrl, { waitUntil: 'networkidle' });
  const studioForm2 = studioFormOf();
  if (!(await checked(studioRow(studioForm2, 'tt-render'), 'st_notify_tt-render', 'tt-comp'))) fail('studio Rendering -> Compositing did not persist');
  if (!(await checked(studioRow(studioForm2, 'tt-render'), 'st_notify_tt-render', 'tt-anim'))) fail('studio Rendering -> Animation did not persist');
  if (!(await checked(studioRow(studioForm2, 'tt-lay'), 'st_notify_tt-lay', 'tt-anim'))) fail('untouched studio Layout -> Animation was lost in the save');
  if (!(await checked(studioRow(studioForm2, 'tt-lay'), 'st_notify_tt-lay', 'tt-light'))) fail('untouched studio Layout -> Lighting was lost in the save');

  await page.goto(url, { waitUntil: 'networkidle' });
  const overrideRow2 = id => page.locator(`form[data-handoff-override-root] [data-ov-row="${id}"]`);
  if ((await overrideRow2('tt-lay').locator('select[name="ov_mode_tt-lay"]').inputValue()) !== 'custom') fail('override Layout mode did not persist as "custom"');
  if (!(await checked(overrideRow2('tt-lay'), 'ov_notify_tt-lay', 'tt-comp'))) fail('override Layout -> Compositing did not persist');
  if ((await overrideRow2('tt-render').locator('select[name="ov_mode_tt-render"]').inputValue()) !== 'none') fail('override Rendering mode did not persist as "none"');
  await page.screenshot({ path: shot('03_editors_saved.png'), fullPage: true });

  await browser.close();
  console.log('All browser verification checks passed successfully!');
})().catch(error => {
  console.error(error);
  process.exit(1);
});
