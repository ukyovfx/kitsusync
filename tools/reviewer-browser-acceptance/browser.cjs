const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const base = process.env.KITSUSYNC_REVIEWER_BROWSER_URL;
const output = process.env.KITSUSYNC_REVIEWER_BROWSER_OUTPUT;
const guildID = process.env.KITSUSYNC_REVIEWER_BROWSER_GUILD;
const head = process.env.KITSUSYNC_REVIEWER_BROWSER_SHA || 'local';
const username = 'manager@synthetic.invalid';
const password = 'synthetic-browser-password';
if (!base || !output || !guildID) throw new Error('isolated acceptance inputs are missing');
fs.mkdirSync(output, { recursive: true });

const records = [];
const errors = [];
function isNotificationsApplyRequest(request) {
  const actual = new URL(request.url());
  const expected = new URL('/bot/admin/projects?apply_notifications=1', base);
  return request.method() === 'POST' && actual.origin === expected.origin && actual.pathname === expected.pathname && actual.search === expected.search;
}
const locales = [
  {
    lang: 'en', automatic: 'Automatic', overrides: 'Additional', tabs: ['Overview', 'Notifications', 'Team', 'Settings'],
    forumHeadings: ['Task Type → forum'],
  },
  {
    lang: 'ja', automatic: '自動', overrides: '追加', tabs: ['概要', '通知', 'チーム', '設定'],
    forumHeadings: ['タスクタイプ → フォーラム'],
  },
];
const compositingAutomatic = ['@Guild Nick Supervisor', '@Global Name Fallback', '@username-fallback'];
const animationAutomatic = ['@Wrong Department Global'];
const viewports = [
  { name: 'desktop', width: 1440, height: 1000 },
  { name: 'mobile', width: 390, height: 844 },
];
const backgroundViewports = [
  { name: 'desktop-1440', width: 1440, height: 900 },
  { name: 'desktop-1920', width: 1920, height: 1080 },
  { name: 'mobile', width: 390, height: 844 },
];

async function record(page, route, locale, viewport, state, detail) {
  const layout = await page.evaluate(() => {
    const viewport = document.documentElement.clientWidth;
    const panel = document.querySelector('#panel-notifications');
    const notifications = document.querySelector('.production-notifications');
    const offenders = [...document.body.querySelectorAll('*')].map(element => {
      const rect = element.getBoundingClientRect();
      const style = getComputedStyle(element);
      return {
        tag: element.tagName,
        id: element.id,
        className: typeof element.className === 'string' ? element.className.slice(0, 100) : '',
        left: Math.round(rect.left),
        right: Math.round(rect.right),
        width: Math.round(rect.width),
        minWidth: style.minWidth,
        gridColumns: style.gridTemplateColumns,
        overflowX: style.overflowX,
      };
    }).filter(element => element.right > viewport + 2 || element.left < -2).slice(0, 12);
    return {
      document: document.documentElement.scrollWidth,
      body: document.body.scrollWidth,
      viewport,
      notificationsGrid: panel ? getComputedStyle(panel).gridTemplateColumns : '',
      notificationsMinWidth: notifications ? getComputedStyle(notifications).minWidth : '',
      offenders,
    };
  });
  if (layout.document > layout.viewport || layout.body > layout.viewport) {
    throw new Error(`${route} overflows at ${viewport}: ${JSON.stringify(layout)}`);
  }
  const body = await page.locator('body').innerText();
  if (body.includes('\uFFFD') || body.includes('Ã') || body.includes('ï¿½')) throw new Error(`${route} contains mojibake at ${locale}`);
  records.push({ route, locale, viewport, state, detail });
}

async function fixture(page, scenario) {
  const response = await page.request.get(`${base}/__fixture?scenario=${encodeURIComponent(scenario)}`);
  if (response.status() !== 204) throw new Error(`synthetic fixture rejected state ${scenario}`);
}

async function gotoWFARecipients(page, locale, extra = '') {
  await page.goto(`${base}/bot/admin/projects?project=reviewer-production&tab=notifications&lang=${locale.lang}${extra}`, { waitUntil: 'networkidle' });
}

// Keyboard focus must show a ring on every visible input, select and textarea:
// computed outline and, for text-like controls, box-shadow.
async function assertFocusRing(page, label) {
  const controls = page.locator('main input:not([type="hidden"]), main select, main textarea');
  const total = await controls.count();
  let checked = 0;
  for (let index = 0; index < total; index += 1) {
    const control = controls.nth(index);
    if (!(await control.isVisible())) continue;
    await control.focus();
    await page.waitForTimeout(300);
    const style = await control.evaluate(node => {
      const computed = getComputedStyle(node);
      return { type: node.type || node.tagName, outlineStyle: computed.outlineStyle, outlineWidth: parseFloat(computed.outlineWidth), shadow: computed.boxShadow, name: node.getAttribute('name') || node.id || '' };
    });
    const textLike = !['checkbox', 'radio'].includes(style.type);
    if (style.outlineStyle === 'none' || style.outlineWidth < 2 || (textLike && (style.shadow === 'none' || /^rgba\(0, 0, 0, 0\) 0px 0px 0px 0px/.test(style.shadow)))) {
      throw new Error(`Focus ring is not visible on ${label} control ${style.name} (${style.type}): ${JSON.stringify(style)}`);
    }
    checked += 1;
  }
  if (!checked) throw new Error(`No visible form control to check the focus ring on ${label}`);
  return checked;
}

async function gotoProduction(page, locale, tab, extra = '') {
  await page.goto(`${base}/bot/admin/projects?project=reviewer-production&tab=${tab}&lang=${locale.lang}${extra}`, { waitUntil: 'networkidle' });
}

async function automaticGroup(page, locale) {
	if (await page.locator('[data-current-routing-form]').count()) return page.locator('[data-wfa-automatic]');
	return page.locator('.production-notification-table tbody tr[data-task-type-id="task-comp"] [data-wfa-recipients]');
}

async function assertAutomatic(page, locale, expected, forbidden = []) {
	const group = await automaticGroup(page, locale);
	const compactSummary = group.locator('.production-wfa-chip-row[aria-label]');
	const text = (await group.getAttribute('aria-label')) || ((await compactSummary.count())
		? await compactSummary.getAttribute('aria-label')
		: await group.innerText());
  for (const value of expected) if (!text.includes(value)) throw new Error(`Automatic is missing ${value}`);
  for (const value of forbidden) if (text.includes(value)) throw new Error(`Automatic includes ineligible person ${value}`);
}

async function assertBackgroundCanvas(page, mode, locale, viewport, screenshotName) {
  const canvas = page.locator(`canvas[data-background="${mode}"]`);
  if (await canvas.count() !== 1) throw new Error(`${mode} canvas missing for ${locale.lang}/${viewport.name}`);
  const details = await page.evaluate(() => {
    const canvas = document.querySelector('canvas[data-background]');
    const card = document.querySelector('.login-card');
    const formPanel = card?.querySelector('.section-card');
    const ctx = canvas?.getContext('2d');
    let visible = 0;
    let nonzeroAlpha = 0;
    let maxAlpha = 0;
    let gridCenterAlpha = 0;
    if (ctx) {
      const pixels = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
      const stride = canvas.dataset.background === 'app-dots' ? 4 : 4 * 16;
      const minVisibleAlpha = canvas.dataset.background === 'app-dots' ? 2 : 8;
      for (let i = 3; i < pixels.length; i += 4) {
        if (pixels[i] > 0) nonzeroAlpha++;
        if (pixels[i] > maxAlpha) maxAlpha = pixels[i];
        if (i % stride === 3 && pixels[i] > minVisibleAlpha) visible++;
      }
      if (canvas.dataset.background === 'app-dots') {
        const dpr = canvas.width / canvas.getBoundingClientRect().width;
        gridCenterAlpha = ctx.getImageData(Math.floor(18 * dpr), Math.floor(18 * dpr), 1, 1).data[3];
      }
    }
    let centered = null;
    if (card) {
      const rect = card.getBoundingClientRect();
      centered = {
        x: Math.abs(rect.left + rect.width / 2 - innerWidth / 2),
        y: Math.abs(rect.top + rect.height / 2 - innerHeight / 2),
      };
    }
    const cardBackground = card ? getComputedStyle(card).backgroundColor : '';
    const panelBackground = formPanel ? getComputedStyle(formPanel).backgroundColor : '';
    const cardRect = card?.getBoundingClientRect();
    const panelRect = formPanel?.getBoundingClientRect();
    const isOpaqueRGB = color => /^rgb\(\s*\d+\s*,\s*\d+\s*,\s*\d+\s*\)$/.test(color);
    const orangePixelsUnder = element => {
      if (!canvas || !ctx || !element || getComputedStyle(canvas).display === 'none') return 0;
      const r = element.getBoundingClientRect();
      const canvasRect = canvas.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0 || canvasRect.width <= 0 || canvasRect.height <= 0) return 0;
      const scale = canvas.width / canvasRect.width;
      const left = Math.max(0, Math.floor(r.left * scale));
      const top = Math.max(0, Math.floor(r.top * scale));
      const right = Math.min(canvas.width, Math.ceil(r.right * scale));
      const bottom = Math.min(canvas.height, Math.ceil(r.bottom * scale));
      const data = ctx.getImageData(left, top, right - left, bottom - top).data;
      let count = 0;
      for (let i = 0; i < data.length; i += 4 * 8) {
        if (data[i + 3] > 70 && data[i] > 100 && data[i + 1] > 14 && data[i + 1] < 150 && data[i + 2] < 100) count++;
      }
      return count;
    };
    return {
      visible, centered,
      canvasSize: canvas ? [canvas.width, canvas.height] : null,
      nonzeroAlpha, maxAlpha, gridCenterAlpha,
      profile: canvas?.dataset.profile || '',
      gridSpacing: canvas?.dataset.gridSpacing || '',
      gridOrigin: canvas?.dataset.gridOrigin || '',
      cardBackground, panelBackground,
      cardOpaque: isOpaqueRGB(cardBackground),
      panelOpaque: isOpaqueRGB(panelBackground),
      canvasDisplay: canvas ? getComputedStyle(canvas).display : null,
      foregroundSamples: cardRect && panelRect ? [
        { name: 'card', x: Math.floor(cardRect.left + 8), y: Math.floor(cardRect.top + cardRect.height * .72) },
        { name: 'form panel', x: Math.floor(panelRect.left + 8), y: Math.floor(panelRect.top + panelRect.height * .5) },
      ] : [],
      canvasOrangeUnderCard: orangePixelsUnder(card),
      canvasOrangeUnderPanel: orangePixelsUnder(formPanel),
      width: document.documentElement.scrollWidth,
      clientWidth: document.documentElement.clientWidth,
      lang: document.documentElement.lang,
      bodyBackgroundColor: getComputedStyle(document.body).backgroundColor,
      bodyBackgroundImage: getComputedStyle(document.body).backgroundImage,
      gutterBackground: getComputedStyle(document.documentElement).backgroundColor,
    };
  });
  if (!(mode === 'login-fabric' && viewport.name === 'mobile') && details.visible < 3) throw new Error(`${mode} canvas is visually empty for ${locale.lang}/${viewport.name}: ${JSON.stringify({ visible: details.visible, canvasSize: details.canvasSize, nonzeroAlpha: details.nonzeroAlpha, maxAlpha: details.maxAlpha, gridCenterAlpha: details.gridCenterAlpha })}`);
  if (mode === 'app-dots') {
    const grid = await plusGridSnapshot(page);
    const spacing = viewport.width < 600 ? 36 : 42;
    const expectedCount = Math.ceil((viewport.width - 18) / spacing) * Math.ceil((viewport.height - 18) / spacing);
    const edgeMean = grid?.edgeAlpha.reduce((sum, value) => sum + value, 0) / (grid?.edgeAlpha.length || 1);
    if (!grid || grid.profile !== 'app-plus-grid' || grid.symbol !== 'plus' || Number(grid.spacing) !== spacing || Number(grid.origin) !== 18 || grid.positions.length !== expectedCount) {
      throw new Error(`authenticated app background is not the fixed plus grid at ${locale.lang}/${viewport.name}: ${JSON.stringify({ ...grid, expectedCount })}`);
    }
    if (grid.centerAlpha > 24 || edgeMean <= grid.centerAlpha) {
      throw new Error(`authenticated edge haze is not faint/edge-concentrated at ${locale.lang}/${viewport.name}: ${JSON.stringify({ edgeMean, centerAlpha: grid.centerAlpha })}`);
    }
    if (details.bodyBackgroundColor !== 'rgb(7, 7, 7)' || details.bodyBackgroundImage !== 'none') {
      throw new Error(`authenticated page base is not uniform/dark at ${locale.lang}/${viewport.name}: ${JSON.stringify({ color: details.bodyBackgroundColor, image: details.bodyBackgroundImage })}`);
    }
    if (grid.glyphArmAlpha.some(alpha => alpha < 12) || grid.glyphArmReachAlpha.some(alpha => alpha < 10) || grid.glyphDiagonalAlpha > Math.min(...grid.glyphArmAlpha) * .6) {
      throw new Error(`authenticated grid glyph is not a readable small plus at ${locale.lang}/${viewport.name}: ${JSON.stringify({ arms: grid.glyphArmAlpha, armReach: grid.glyphArmReachAlpha, diagonal: grid.glyphDiagonalAlpha })}`);
    }
  }
  if (mode === 'login-fabric' && (!details.cardOpaque || !details.panelOpaque)) {
    throw new Error(`login foreground surfaces are translucent at ${viewport.name}: ${JSON.stringify({ card: details.cardBackground, panel: details.panelBackground })}`);
  }
  if (mode === 'login-fabric' && viewport.name !== 'mobile' && (details.canvasOrangeUnderCard < 1 || details.canvasOrangeUnderPanel < 1)) {
    throw new Error(`fabric no longer flows geometrically behind the Login card/form at ${viewport.name}: ${JSON.stringify({ card: details.canvasOrangeUnderCard, panel: details.canvasOrangeUnderPanel })}`);
  }
  if (mode === 'login-fabric' && viewport.name === 'mobile' && (details.nonzeroAlpha !== 0 || details.canvasDisplay !== 'none')) throw new Error(`mobile Login fabric is still visible for ${locale.lang}: ${JSON.stringify({ alpha: details.nonzeroAlpha, display: details.canvasDisplay })}`);
  if (details.width > details.clientWidth) throw new Error(`${mode} canvas caused horizontal overflow at ${viewport.name}`);
  if (details.lang !== locale.lang) throw new Error(`${mode} page language mismatch for ${locale.lang}`);
  if (details.gutterBackground !== 'rgb(7, 7, 7)') throw new Error(`${mode} scrollbar gutter is not using the dark page background at ${viewport.name}`);
  if (mode === 'login-fabric' && (!details.centered || details.centered.x > 8 || details.centered.y > 8)) {
    throw new Error(`login card lost centered composition at ${viewport.name}: ${JSON.stringify(details.centered)}`);
  }
  const screenshot = await page.screenshot({ path: path.join(output, screenshotName), fullPage: false });
  if (mode === 'login-fabric') {
    const samples = await page.evaluate(async ({ image, points }) => {
      const decoded = new Image();
      decoded.src = `data:image/png;base64,${image}`;
      await decoded.decode();
      const sampleCanvas = document.createElement('canvas');
      sampleCanvas.width = decoded.width;
      sampleCanvas.height = decoded.height;
      const sampleContext = sampleCanvas.getContext('2d');
      sampleContext.drawImage(decoded, 0, 0);
      return points.map(point => ({
        name: point.name,
        rgba: [...sampleContext.getImageData(point.x, point.y, 1, 1).data],
      }));
    }, { image: screenshot.toString('base64'), points: details.foregroundSamples });
    for (const sample of samples) {
      if (!sample.rgba || sample.rgba[0] > 70 || sample.rgba[1] > 70 || sample.rgba[2] > 70) {
        throw new Error(`Login ${sample.name} screenshot pixel is not an opaque dark foreground sample at ${viewport.name}: ${JSON.stringify(sample)}`);
      }
    }
  }
  await record(page, mode === 'login-fabric' ? '/bot/login' : '/bot/admin', locale.lang, viewport.name, 'background rendered', `${mode}; visible canvas pixels=${details.visible}; centered card=${JSON.stringify(details.centered)}`);
}

async function localCanvasAlpha(page, x, y, radius) {
  return page.evaluate(({ x, y, radius }) => {
    const canvas = document.querySelector('canvas[data-background]');
    const ctx = canvas?.getContext('2d');
    if (!canvas || !ctx) return 0;
    const dpr = canvas.width / canvas.getBoundingClientRect().width;
    const left = Math.max(0, Math.floor((x - radius) * dpr));
    const top = Math.max(0, Math.floor((y - radius) * dpr));
    const right = Math.min(canvas.width, Math.ceil((x + radius) * dpr));
    const bottom = Math.min(canvas.height, Math.ceil((y + radius) * dpr));
    const pixels = ctx.getImageData(left, top, right - left, bottom - top).data;
    let sum = 0;
    for (let i = 3; i < pixels.length; i += 4) sum += pixels[i];
    return sum;
  }, { x, y, radius });
}

async function plusGridSnapshot(page) {
  return page.evaluate(() => {
    const canvas = document.querySelector('canvas[data-background="app-dots"]');
    const ctx = canvas?.getContext('2d');
    if (!canvas || !ctx) return null;
    const spacing = innerWidth < 600 ? 36 : 42;
    const origin = 18;
    const dpr = canvas.width / canvas.getBoundingClientRect().width;
    const pixels = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
    const positions = [];
    for (let y = origin; y < innerHeight; y += spacing) {
      for (let x = origin; x < innerWidth; x += spacing) {
        const px = Math.round(x * dpr), py = Math.round(y * dpr);
        let alpha = 0;
        for (let dy = -1; dy <= 1; dy++) for (let dx = -1; dx <= 1; dx++) {
          const sx = Math.max(0, Math.min(canvas.width - 1, px + dx));
          const sy = Math.max(0, Math.min(canvas.height - 1, py + dy));
          alpha = Math.max(alpha, pixels[(sy * canvas.width + sx) * 4 + 3]);
        }
        if (alpha > 20) positions.push(`${x},${y}`);
      }
    }
    const sampleAlpha = (x, y) => { const sx = Math.max(0, Math.min(canvas.width - 1, Math.round(x * dpr))), sy = Math.max(0, Math.min(canvas.height - 1, Math.round(y * dpr))); return pixels[(sy * canvas.width + sx) * 4 + 3]; };
    const edgeAlpha = [sampleAlpha(8, innerHeight * .24), sampleAlpha(innerWidth - 8, innerHeight * .72), sampleAlpha(innerWidth * .78, 8), sampleAlpha(innerWidth * .22, innerHeight - 8)];
    const glyphX = origin + Math.round((innerWidth * .5 - origin) / spacing) * spacing;
    const glyphY = origin + Math.round((innerHeight * .5 - origin) / spacing) * spacing;
    const glyphArmAlpha = [sampleAlpha(glyphX - 1, glyphY), sampleAlpha(glyphX + 1, glyphY), sampleAlpha(glyphX, glyphY - 1), sampleAlpha(glyphX, glyphY + 1)];
    const glyphArmReachAlpha = [sampleAlpha(glyphX - 2, glyphY), sampleAlpha(glyphX + 2, glyphY), sampleAlpha(glyphX, glyphY - 2), sampleAlpha(glyphX, glyphY + 2)];
    const glyphDiagonalAlpha = sampleAlpha(glyphX + 1, glyphY + 1);
    return {
      profile: canvas.dataset.profile,
      symbol: canvas.dataset.gridSymbol,
      spacing: canvas.dataset.gridSpacing,
      origin: canvas.dataset.gridOrigin,
      positions,
      edgeAlpha,
      centerAlpha: sampleAlpha(innerWidth * .5 + 11, innerHeight * .5 + 11),
      glyphArmAlpha,
      glyphArmReachAlpha,
      glyphDiagonalAlpha,
    };
  });
}

async function plusPixel(page, x, y) {
  return page.evaluate(({ x, y }) => {
    const canvas = document.querySelector('canvas[data-background="app-dots"]');
    const ctx = canvas?.getContext('2d');
    if (!canvas || !ctx) return null;
    const dpr = canvas.width / canvas.getBoundingClientRect().width;
    return [...ctx.getImageData(Math.round(x * dpr), Math.round(y * dpr), 1, 1).data];
  }, { x, y });
}

async function fabricPeakY(page, x) {
  return page.evaluate(x => {
    const canvas = document.querySelector('canvas[data-background="login-fabric"]');
    const ctx = canvas?.getContext('2d');
    if (!canvas || !ctx) return null;
    const scale = canvas.width / canvas.getBoundingClientRect().width;
    const center = Math.max(0, Math.min(canvas.width - 1, Math.floor(x * scale)));
    const half = Math.floor(18 * scale);
    const left = Math.max(0, center - half);
    const right = Math.min(canvas.width, center + half);
    const data = ctx.getImageData(left, 0, right - left, canvas.height).data;
    let bestY = 0, best = 0;
    for (let y = 0; y < canvas.height; y++) {
      let row = 0;
      for (let px = 0; px < right - left; px++) row += data[(y * (right - left) + px) * 4 + 3];
      if (row > best) { best = row; bestY = y; }
    }
    return best > 0 ? bestY / scale : null;
  }, x);
}

async function assertLoginFabricGoldStandard(page, locale, viewport) {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.waitForTimeout(100);
  if (viewport.name === 'mobile') {
    const mobileFrame = await page.evaluate(() => {
      const canvas = document.querySelector('canvas[data-background="login-fabric"]');
      const pixels = canvas?.getContext('2d')?.getImageData(0, 0, canvas.width, canvas.height).data;
      const card = document.querySelector('.login-card');
      let count = 0;
      if (pixels) for (let i = 3; i < pixels.length; i += 4 * 16) if (pixels[i] > 8) count++;
      const rect = card?.getBoundingClientRect();
      return {
        count,
        profile: canvas?.dataset.profile,
        display: canvas ? getComputedStyle(canvas).display : null,
        centered: rect ? { x: Math.abs(rect.left + rect.width / 2 - innerWidth / 2), y: Math.abs(rect.top + rect.height / 2 - innerHeight / 2) } : null,
        width: innerWidth,
        overflow: document.documentElement.scrollWidth > document.documentElement.clientWidth,
      };
    });
    if (mobileFrame.count !== 0 || mobileFrame.display !== 'none' || mobileFrame.profile !== 'mobile-no-fabric') throw new Error(`mobile Login waves were not hidden at ${locale.lang}: ${JSON.stringify(mobileFrame)}`);
    if (!mobileFrame.centered || mobileFrame.centered.x > 8 || mobileFrame.centered.y > 8 || mobileFrame.overflow) {
      throw new Error(`mobile login card or viewport layout is invalid at ${locale.lang}: ${JSON.stringify(mobileFrame)}`);
    }
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.waitForTimeout(100);
    const staticFrame = await page.locator('canvas[data-background="login-fabric"]').evaluate(canvas => canvas.toDataURL());
    await page.waitForTimeout(350);
    const reducedFrame = await page.locator('canvas[data-background="login-fabric"]').evaluate(canvas => canvas.toDataURL());
    if (reducedFrame !== staticFrame) throw new Error(`mobile Login background changed under reduced motion at ${locale.lang}`);
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    await page.mouse.move(0, 0);
    await page.waitForTimeout(200);
    await page.mouse.move(mobileFrame.width * .30, 420);
    await page.waitForTimeout(100);
    if (await page.locator('canvas[data-background="login-fabric"]').evaluate(canvas => canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data.some((value, index) => index % 4 === 3 && value !== 0))) {
      throw new Error(`mobile pointer interaction rendered Login waves for ${locale.lang}`);
    }
    records.push({ route: '/bot/login', locale: locale.lang, viewport: viewport.name, state: 'no Login waves on phone widths', detail: 'fabric canvas hidden; centered card; no overflow; reduced-motion and pointer checks remained static' });
    return;
  }
  const geometry = await page.evaluate(() => {
    const canvas = document.querySelector('canvas[data-background="login-fabric"]');
    const card = document.querySelector('.login-card');
    if (!canvas || !card) return null;
    const rect = card.getBoundingClientRect();
    const width = document.documentElement.clientWidth;
    const centerY = rect.top + rect.height * .5;
    return {
      width,
      canvasWidth: canvas.getBoundingClientRect().width,
      centerY,
      cardCenterX: rect.left + rect.width * .5,
      cardLeft: rect.left,
      cardRight: rect.right,
      rows: Number(canvas.dataset.meshRows),
      spacing: Number(canvas.dataset.meshSpacingX),
      profile: canvas.dataset.profile,
      tiers: canvas.dataset.tierCounts.split(',').map(Number),
      streamDistance: Number(canvas.dataset.streamDistance),
    };
  });
  if (!geometry || Math.abs(geometry.canvasWidth - geometry.width) > 1 || Math.abs(geometry.cardCenterX - geometry.width / 2) > 8) {
    throw new Error(`login ribbon or card is not aligned to the viewport at ${viewport.name}: ${JSON.stringify(geometry)}`);
  }
  if (geometry.profile !== 'gold-standard-desktop' || geometry.rows !== 26 || geometry.spacing !== 7) {
    throw new Error(`desktop fabric departed from the Gold Standard density at ${viewport.name}: ${JSON.stringify(geometry)}`);
  }
  const visual = await page.evaluate(() => {
    const canvas = document.querySelector('canvas[data-background="login-fabric"]');
    const data = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data;
    let visible = 0, orange = 0, luminance = 0;
    for (let i = 0; i < data.length; i += 4) {
      if (data[i + 3] > 8) visible++;
      if (data[i + 3] > 70 && data[i] > 100 && data[i + 1] > 14 && data[i + 1] < 150) orange++;
      luminance += (data[i] * .2126 + data[i + 1] * .7152 + data[i + 2] * .0722) * data[i + 3] / 255;
    }
    return { visible, orange, luminance };
  });
  const tierTotal = geometry.tiers.reduce((sum, count) => sum + count, 0);
  const midBrightTiers = geometry.tiers.slice(4).reduce((sum, count) => sum + count, 0);
  if (tierTotal < 500 || midBrightTiers < 50 || visual.orange < 30 || visual.luminance < 10000) {
    throw new Error(`desktop fabric density/brightness fell below the prototype class at ${viewport.name}: ${JSON.stringify({ tierTotal, midBrightTiers, visual })}`);
  }
  const leftReach = await localCanvasAlpha(page, geometry.cardLeft - 14, geometry.centerY, 48);
  const rightReach = await localCanvasAlpha(page, geometry.cardRight + 14, geometry.centerY, 48);
  if (leftReach < 20 || rightReach < 20) throw new Error(`fabric does not reach the card edges at ${viewport.name}: ${leftReach}/${rightReach}`);
  const firstStream = geometry.streamDistance;
  await page.waitForTimeout(650);
  const laterStream = await page.locator('canvas[data-background="login-fabric"]').evaluate(canvas => Number(canvas.dataset.streamDistance));
  if (laterStream - firstStream < 5) throw new Error(`longitudinal stream did not move at ${viewport.name}: ${firstStream} -> ${laterStream}`);
  records.push({
    route: '/bot/login', locale: locale.lang, viewport: viewport.name,
    state: 'prototype Gold Standard fabric',
    detail: `26 strands at 7px; ${tierTotal} particles, ${midBrightTiers} mid/bright-tier particles, ${visual.orange} sampled orange pixels; card-edge activity ${leftReach}/${rightReach}; stream distance ${firstStream.toFixed(1)} -> ${laterStream.toFixed(1)}`,
  });
  await page.emulateMedia({ reducedMotion: 'no-preference' });
}

(async () => {
  const browser = await chromium.launch({ headless: true, args: ['--disable-dev-shm-usage'] });
  try {
    const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, acceptDownloads: false });
    await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(base).origin });
    const page = await context.newPage();
    await page.addInitScript(() => {
      window.addEventListener('unhandledrejection', event => {
        const reason = event.reason;
        console.error(`Unhandled promise rejection: ${reason && reason.message ? reason.message : String(reason)}`);
      });
    });
    let expectedStaleApply = null;
    let expectedForumTagRefusal = null;
    page.on('pageerror', error => errors.push(error.message));
    page.on('console', message => {
      if (message.type() !== 'error') return;
      const text = message.text();
      const isExpectedConflictConsole = /^Failed to load resource: the server responded with a status of 409 \(Conflict\)$/.test(text);
      if (isExpectedConflictConsole && expectedStaleApply?.active && expectedStaleApply.requestSeen) {
        expectedStaleApply.console409Messages.push(text);
        return;
      }
      const isExpectedRefusalConsole = /^Failed to load resource: the server responded with a status of 400 \(Bad Request\)$/.test(text);
      if (isExpectedRefusalConsole && expectedForumTagRefusal?.active) {
        expectedForumTagRefusal.console400Messages.push(text);
        return;
      }
      errors.push(text);
    });
    page.on('response', response => {
      if (response.status() < 400) return;
      const request = response.request();
      const staleScenario = expectedStaleApply;
      if (response.status() === 409 && staleScenario?.active && staleScenario.requestSeen && isNotificationsApplyRequest(request) && staleScenario.responseCount === 0) {
        staleScenario.responseCount += 1;
        staleScenario.responseStatus = response.status();
        return;
      }
      if (response.status() === 400 && expectedForumTagRefusal?.active && request.method() === 'POST' && new URL(request.url()).pathname === '/bot/admin/forum') {
        expectedForumTagRefusal.responseCount += 1;
        return;
      }
      errors.push(`HTTP ${response.status()} ${request.method()} ${new URL(request.url()).pathname}`);
    });
    const interceptedExternal = [];
    await page.route('**/*', route => {
      const url = new URL(route.request().url());
      if (url.origin === new URL(base).origin) return route.continue();
      if (url.hostname === 'fonts.googleapis.com' || url.hostname === 'fonts.gstatic.com') {
        interceptedExternal.push(url.hostname);
        return route.fulfill({ status: 200, contentType: url.hostname === 'fonts.googleapis.com' ? 'text/css' : 'font/woff2', body: '' });
      }
      errors.push(`unexpected browser origin ${url.origin}`);
      return route.abort();
    });

    // Background acceptance is independent of the existing Current IA route checks.
    for (const locale of locales) {
      for (const viewport of backgroundViewports) {
        await page.setViewportSize({ width: viewport.width, height: viewport.height });
        await page.goto(`${base}/bot/login?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        if (locale === locales[0] && viewport === backgroundViewports[0]) {
          const iconHref = await page.locator('link[rel="icon"]').first().getAttribute('href');
          if (iconHref !== '/favicon.ico') throw new Error(`page icon link is unexpected: ${iconHref}`);
          const iconLinks = await page.locator('link[rel="icon"]').evaluateAll(nodes => nodes.map(node => ({ href: node.getAttribute('href'), type: node.getAttribute('type') })));
          if (!iconLinks.some(icon => icon.href === '/kitsusync.svg' && icon.type === 'image/svg+xml')) throw new Error('page does not reference the supplied KitsuSync SVG icon');
          const response = await page.request.get(`${base}${iconHref}`);
          const favicon = { status: response.status(), type: response.headers()['content-type'], bytes: (await response.body()).byteLength };
          if (favicon.status !== 200 || favicon.type !== 'image/x-icon' || favicon.bytes === 0) throw new Error(`favicon response is invalid: ${JSON.stringify(favicon)}`);
          records.push({ route: '/favicon.ico', locale: locale.lang, viewport: viewport.name, state: 'served', detail: `HTTP ${favicon.status}; ${favicon.type}; ${favicon.bytes} bytes` });
          const svgIcon = await page.request.get(`${base}/kitsusync.svg`);
          if (svgIcon.status() !== 200 || svgIcon.headers()['content-type'] !== 'image/svg+xml' || !(await svgIcon.text()).includes('fill: #fc8742')) throw new Error('supplied KitsuSync SVG icon did not serve correctly');
        }
        await assertBackgroundCanvas(page, 'login-fabric', locale, viewport, `login-background-${locale.lang}-${viewport.name}.png`);
        await assertLoginFabricGoldStandard(page, locale, viewport);
      }
    }
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`${base}/bot/login?lang=en`, { waitUntil: 'networkidle' });
    const loginCard = await page.locator('.login-card').boundingBox();
    const loginPointer = { x: Math.max(5, loginCard.x - 58), y: loginCard.y + loginCard.height * .5 };
    await page.mouse.move(0, 0);
    await page.waitForTimeout(1000);
    const clothY = await fabricPeakY(page, loginPointer.x);
    if (clothY === null) throw new Error('login fabric has no measurable cloth near the card edge');
    const farY = clothY > 450 ? 8 : 892;
    await page.mouse.move(loginPointer.x, farY);
    await page.waitForTimeout(1300);
    const falseTrigger = await page.locator('canvas[data-background="login-fabric"]').evaluate(canvas => Number(canvas.dataset.maxPointerGust));
    if (falseTrigger > .01) throw new Error(`same-X pointer far from the cloth triggered a gust (${falseTrigger})`);
    await page.mouse.move(loginPointer.x, clothY);
    await page.waitForTimeout(1300);
    const trueTrigger = await page.locator('canvas[data-background="login-fabric"]').evaluate(canvas => Number(canvas.dataset.maxPointerGust));
    const localAfter = await localCanvasAlpha(page, loginPointer.x, clothY, 42);
    if (trueTrigger < .10 || localAfter < 1) throw new Error(`pointer near cloth did not produce a local gust (${falseTrigger} -> ${trueTrigger}; rendered activity ${localAfter})`);
    records.push({ route: '/bot/login', locale: 'en', viewport: 'desktop-1440', state: '2D local pointer gust', detail: `same-X far pointer max gust=${falseTrigger}; pointer at cloth peak y=${clothY} max gust=${trueTrigger}; local rendered activity=${localAfter}; no repulsion` });

    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.waitForTimeout(100);
    const reducedLogin = await page.locator('canvas[data-background="login-fabric"]').evaluate(canvas => canvas.toDataURL());
    await page.waitForTimeout(500);
    if (await page.locator('canvas[data-background="login-fabric"]').evaluate(canvas => canvas.toDataURL()) !== reducedLogin) {
      throw new Error('login fabric continued animating under reduced-motion preference');
    }
    records.push({ route: '/bot/login', locale: 'en', viewport: 'desktop-1440', state: 'reduced motion', detail: 'canvas frame remained stable with reduced motion enabled' });
    await page.emulateMedia({ reducedMotion: 'no-preference' });

    // Enter the sensitive Connections edit route as the ordinary login target.
    // The normal login flow grants its existing short recent-auth window; this
    // lets the visual reference capture render without bypassing the guard.
    await page.goto(`${base}/bot/admin/bot?edit=1&lang=en`, { waitUntil: 'networkidle' });
    if (!page.url().includes('/bot/login')) throw new Error('protected Connections edit route did not redirect to login');
    const unauthenticatedWrite = await page.request.post(`${base}/bot/admin/projects`, {
      form: { action: 'add_production_reviewer_target', project_id: 'reviewer-production', task_type_id: 'task-comp', target_kind: 'user', target_id: '22222222222222234' },
      maxRedirects: 0,
    });
    if (unauthenticatedWrite.status() !== 303 || !unauthenticatedWrite.headers()['location']?.includes('/bot/login')) {
      throw new Error('unauthenticated Reviewer write was not redirected to normal login');
    }
    await page.locator('#login-email').fill(username);
    await page.locator('#login-password').fill(password);
    await page.getByRole('button', { name: 'Login', exact: true }).click();
    await page.waitForURL(url => url.pathname === '/bot/admin/bot' && url.searchParams.get('edit') === '1', { timeout: 10000 });
    if (await context.cookies(base).then(cookies => !cookies.some(cookie => cookie.name === 'kitsu_admin_session' && cookie.httpOnly))) {
      throw new Error('normal login did not establish the HttpOnly KitsuSync session');
    }
    records.push({ route: '/bot/login', locale: 'en', viewport: 'desktop', state: 'synthetic manager login', detail: 'normal form authenticated against the isolated Kitsu fixture and received a server-created HttpOnly session' });

    // Production connection wizard click-through: drive the real GET/POST forms
    // 2(task statuses)→3(Production)→4(Server)→5(Plan)→6(Review) inside the same
    // authenticated context. Step 2 must be saved before Production is reachable.
    await fixture(page, 'unconnected-production');
    await page.goto(`${base}/bot/setup?wizard_step=2&lang=en`, { waitUntil: 'networkidle' });
    await page.locator('form[action*="/bot/admin/bot/statuses"] button[type="submit"]').click();
    await page.waitForURL(url => url.searchParams.get('wizard_step') === '2' && url.searchParams.get('msg') === 'saved', { timeout: 10000 });
    await page.locator('a[href*="wizard_step=3"]').first().click();
    await page.waitForURL(url => url.searchParams.get('wizard_step') === '3', { timeout: 10000 });
    await page.locator('#wizard-production').selectOption('reviewer-unconnected');
    await page.locator('form.section-stack button[type="submit"]').click();
    await page.waitForURL(url => url.searchParams.get('wizard_step') === '4' && url.searchParams.get('project') === 'reviewer-unconnected', { timeout: 10000 });
    await page.locator('#wizard-server').selectOption(guildID);
    await page.locator('form.section-stack button[type="submit"]').click();
    await page.waitForURL(url => url.searchParams.get('wizard_step') === '5', { timeout: 10000 });
    await page.locator('.wizard-plan-form button[type="submit"]').click();
    await page.waitForURL(url => url.searchParams.get('wizard_step') === '6', { timeout: 10000 });
    const reviewSummary = await page.locator('.wizard-connection-summary').innerText();
    for (const expected of ['Synthetic Unconnected Production', 'Synthetic Discord']) {
      if (!reviewSummary.includes(expected)) throw new Error(`review summary is missing ${expected}`);
    }
    await page.screenshot({ path: path.join(output, 'wizard-review-desktop.png'), fullPage: true });
    records.push({ route: '/bot/setup', locale: 'en', viewport: 'desktop', state: 'wizard click-through 2→3→4→5', detail: `review summary showed ${JSON.stringify(reviewSummary.slice(0, 120))}` });
    await fixture(page, 'ready');

    // Production-detail IA acceptance: this stays in the same authenticated
    // Chromium context and uses only the isolated fixture database/services.
    for (const locale of locales) {
      for (const viewport of viewports) {
        await page.setViewportSize({ width: viewport.width, height: viewport.height });
        await gotoProduction(page, locale, 'overview');
        const tabLinks = page.locator('.production-tabs [role="tab"]');
        const tabLabels = (await tabLinks.allTextContents()).map(text => text.trim());
        if (tabLabels.length !== 4 || JSON.stringify(tabLabels) !== JSON.stringify(locale.tabs)) {
          throw new Error(`Production primary navigation is not the four-section ${locale.lang} set: ${JSON.stringify(tabLabels)}`);
        }
        if (await page.locator('.production-identity').count() !== 1 || (await page.locator('.production-identity').innerText()).includes('Selected Production')) {
          throw new Error(`Production identity header is redundant or missing in ${locale.lang}`);
        }
        const tabTreatment = await page.locator('.production-tabs [role="tab"].active').evaluate(node => {
          const tab = getComputedStyle(node);
          const underline = getComputedStyle(node, '::after');
          const nav = getComputedStyle(node.closest('.production-tabs'));
          return {
            tabBackground: tab.backgroundColor,
            tabRadius: tab.borderRadius,
            tabShadow: tab.boxShadow,
            underlineContent: underline.content,
            underlineHeight: underline.height,
            underlineBottom: underline.bottom,
            navBorderStyle: nav.borderBottomStyle,
          };
        });
        if (tabTreatment.tabBackground !== 'rgba(0, 0, 0, 0)' || tabTreatment.tabRadius !== '0px' || tabTreatment.tabShadow !== 'none' ||
            tabTreatment.underlineContent !== '""' || tabTreatment.underlineHeight !== '2px' || tabTreatment.underlineBottom !== '-7px' || tabTreatment.navBorderStyle !== 'solid') {
          throw new Error(`Production tabs are not plain labels on a shared hairline/underline in ${locale.lang}: ${JSON.stringify(tabTreatment)}`);
        }
        if (await page.locator('.production-summary-card,.production-summary-grid').count()) throw new Error('Overview retained metric-card UI');
        const overview = await page.locator('#panel-overview').innerText();
        for (const expected of [locale.lang === 'ja' ? '状態' : 'Status', locale.lang === 'ja' ? '現在の問題' : 'Current issues', 'Storyboard']) {
          if (!overview.includes(expected)) throw new Error(`Overview is missing real status/activity ${expected} in ${locale.lang}`);
        }
        if (overview.includes('Must not leak') || overview.includes('Current issues (0)')) throw new Error('Overview leaked cross-Production activity or invented a count');
        const overviewSections = await page.locator('.production-overview > .production-settings-section').evaluateAll(sections => sections.map(section => {
          const style = getComputedStyle(section);
          const emptyRows = [...section.querySelectorAll('.production-detail-state-row')].map(row => {
            const rowStyle = getComputedStyle(row);
            return { borderStyle: rowStyle.borderTopStyle, borderWidth: rowStyle.borderTopWidth, radius: rowStyle.borderRadius, background: rowStyle.backgroundColor, height: row.getBoundingClientRect().height };
          });
          return { borderStyle: style.borderTopStyle, borderWidth: style.borderTopWidth, radius: style.borderRadius, background: style.backgroundColor, shadow: style.boxShadow, paddingTop: style.paddingTop, paddingBottom: style.paddingBottom, emptyRows,
            issueRows: section.querySelectorAll('.production-issue-row').length, activityRows: section.querySelectorAll('.activity-row').length };
        }));
        if (overviewSections.length !== 3 || overviewSections.some((section, index) => section.borderStyle !== (index === 0 ? 'none' : 'solid') || (index > 0 && section.borderWidth !== '1px') || section.radius !== '0px' || section.background !== 'rgba(0, 0, 0, 0)' || section.shadow !== 'none' || parseFloat(index === 0 ? section.paddingBottom : section.paddingTop) < 18)) {
          throw new Error(`Overview sections do not follow shared hairline sections in ${locale.lang}: ${JSON.stringify(overviewSections)}`);
        }
        if (overviewSections[1].issueRows === 0 && (overviewSections[1].emptyRows.length !== 1 || overviewSections[1].emptyRows[0].borderStyle !== 'none' || overviewSections[1].emptyRows[0].radius !== '0px' || overviewSections[1].emptyRows[0].height < 38 || overviewSections[1].emptyRows[0].background === 'rgba(0, 0, 0, 0)') ||
            overviewSections[2].activityRows === 0 && (overviewSections[2].emptyRows.length !== 1 || overviewSections[2].emptyRows[0].borderStyle !== 'none' || overviewSections[2].emptyRows[0].radius !== '0px' || overviewSections[2].emptyRows[0].height < 38 || overviewSections[2].emptyRows[0].background === 'rgba(0, 0, 0, 0)')) {
          throw new Error(`Sparse Current Issues/Recent Activity are not inside subdued rows in ${locale.lang}: ${JSON.stringify(overviewSections)}`);
        }
        await page.screenshot({ path: path.join(output, `production-overview-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await page.screenshot({ path: path.join(output, `production-rich-overview-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?tab=overview', locale.lang, viewport.name, 'overview', 'compact status, Current Issues and exact-Production Recent Activity sections remain visible');

        await gotoProduction(page, locale, 'notifications');
        const routingHeadings = (await page.locator('.production-notification-table thead th').allTextContents()).map(text => text.trim());
        if (JSON.stringify(routingHeadings) !== JSON.stringify(['Kitsu Task Type', locale.lang === 'ja' ? 'フォーラム' : 'Forum', locale.lang === 'ja' ? 'WFA通知先' : 'WFA recipients'])) {
          throw new Error(`Notifications routing columns are missing or concatenated in ${locale.lang}: ${JSON.stringify(routingHeadings)}`);
        }
        const compReadRow = page.locator('.production-notification-table tbody tr[data-task-type-id="task-comp"]');
        if (!(await compReadRow.innerText()).includes('#compositing')) throw new Error(`real seeded destination is missing in ${locale.lang}`);
        if (await page.locator('[data-current-routing-form]').count()) throw new Error('Notifications read mode exposed routing edit controls');
        const editLink = page.getByRole('link', { name: locale.lang === 'ja' ? '編集' : 'Edit', exact: true });
        if (await editLink.count() !== 1) throw new Error(`Notifications should show one edit entry point in ${locale.lang}`);
        const readActions = await page.locator('.production-notification-heading').evaluate(node => {
          const badgeElement = node.querySelector('.status-pill');
          const editElement = node.querySelector('a.btn-ghost');
          const badge = badgeElement.getBoundingClientRect();
          const edit = editElement.getBoundingClientRect();
          return {
            badgeTop: badge.top, badgeBottom: badge.bottom, badgeHeight: badge.height,
            editTop: edit.top, editBottom: edit.bottom, editHeight: edit.height,
            badgeClass: badgeElement.className, editClass: editElement.className,
            badgeBackground: getComputedStyle(badgeElement).backgroundColor,
            editBackground: getComputedStyle(editElement).backgroundColor,
          };
        });
        const centered = Math.abs((readActions.badgeTop + readActions.badgeBottom) / 2 - (readActions.editTop + readActions.editBottom) / 2) <= 1;
        // Design system: the status pill is 24px and the Edit action is a regular 40px button, centered on one line.
        const sameHeightRhythm = Math.round(readActions.badgeHeight) === 24 && Math.round(readActions.editHeight) === 40;
        const distinctTreatments = readActions.badgeClass.includes('status-pill') && readActions.editClass.includes('btn-ghost') && readActions.badgeBackground !== readActions.editBackground;
        if (!centered || !sameHeightRhythm || !distinctTreatments) {
          throw new Error(`Notifications Healthy status pill and Edit action must share alignment/height while retaining distinct semantic treatments in ${locale.lang}: ${JSON.stringify(readActions)}`);
        }
        if (await page.locator('#notification-preview,.discord-message-preview,[data-notification-preview-select]').count()) throw new Error(`Removed Notification Preview returned in ${locale.lang}`);
        if (await page.locator('.production-wfa-recipients').count()) throw new Error(`Notifications view retained the former standalone Reviewer section in ${locale.lang}`);
        const effectiveRecipients = await compReadRow.locator('[data-wfa-recipients]').getAttribute('aria-label');
        for (const recipient of compositingAutomatic.concat(['Guild Nick Override', 'Artist Global', '@Reviewers'])) {
          if (!effectiveRecipients.includes(recipient)) throw new Error(`effective WFA recipients omit ${recipient} in ${locale.lang}`);
        }
        if (await compReadRow.locator('[data-wfa-group],.production-wfa-kind').count()) {
          throw new Error(`normal read mode exposes Automatic/Additional implementation provenance in ${locale.lang}`);
        }
        const notificationColumnWidths = await page.locator('.production-notification-table thead th').evaluateAll(nodes => nodes.map(node => Math.round(node.getBoundingClientRect().width)));
        if (notificationColumnWidths.length !== 3 || notificationColumnWidths.some(width => parseFloat(width) <= 0)) throw new Error(`Notifications lost stable three-column geometry in ${locale.lang}: ${JSON.stringify(notificationColumnWidths)}`);
        const effectiveChipRow = compReadRow.locator('[data-wfa-recipients] .production-wfa-chip-row');
        if (await effectiveChipRow.locator('.production-wfa-target-chip').count() !== 2 || await effectiveChipRow.locator('.production-wfa-more-chip').innerText() !== '+4') throw new Error(`effective WFA recipients are not compactly truncated in ${locale.lang}`);
        const summaryAlignment = await compReadRow.locator('[data-wfa-recipients]').evaluate(node => {
          const rect = node.getBoundingClientRect(), table = node.closest('table').getBoundingClientRect();
          return { left: rect.left, right: rect.right, tableLeft: table.left, tableRight: table.right, whiteSpace: getComputedStyle(node).whiteSpace };
        });
        if (summaryAlignment.left < summaryAlignment.tableLeft || summaryAlignment.right > summaryAlignment.tableRight || summaryAlignment.whiteSpace === 'normal') {
          throw new Error(`effective recipient summary is not a compact single-line table value in ${locale.lang}/${viewport.name}: ${JSON.stringify(summaryAlignment)}`);
        }
        const notificationTable = await page.locator('.production-notification-table').evaluate(node => {
          const style = getComputedStyle(node);
          const header = getComputedStyle(node.querySelector('thead th'));
          const firstRow = getComputedStyle(node.querySelector('tbody tr[data-task-type-id] th'));
          return { border: style.borderTopStyle, borderWidth: style.borderTopWidth, radius: style.borderRadius, background: style.backgroundColor, headerBackground: header.backgroundColor, headerPadding: header.paddingBlock, rowPadding: firstRow.paddingBlock };
        });
        if (notificationTable.border !== 'none' || notificationTable.borderWidth !== '0px' || notificationTable.radius !== '0px' || notificationTable.background !== 'rgba(0, 0, 0, 0)' || notificationTable.headerBackground !== 'rgba(0, 0, 0, 0)' || parseFloat(notificationTable.rowPadding) < 12) {
          throw new Error(`Notifications table does not match the open Team table grammar in ${locale.lang}: ${JSON.stringify(notificationTable)}`);
        }
        if (viewport.name === 'mobile') {
          const routeTableOverflow = await page.locator('.production-notification-table').evaluate(node => ({ client: node.clientWidth, scroll: node.scrollWidth, tableClient: node.querySelector('table').clientWidth, tableScroll: node.querySelector('table').scrollWidth }));
          if (routeTableOverflow.scroll > routeTableOverflow.client + 1 || routeTableOverflow.tableScroll > routeTableOverflow.tableClient + 1) throw new Error(`Notifications read table has an internal horizontal scroller on mobile in ${locale.lang}: ${JSON.stringify(routeTableOverflow)}`);
        }
        const recipientChips = await compReadRow.locator('.production-wfa-target-chip,.production-wfa-state-chip,.production-wfa-more-chip').count();
        if (!recipientChips) throw new Error(`Notifications WFA recipients are not rendered as compact chips in ${locale.lang}`);
        const headerControlHeights = await page.locator('.production-notification-actions').evaluate(node => {
          const status = node.querySelector('.status-pill').getBoundingClientRect().height;
          const edit = node.querySelector('.btn-ghost').getBoundingClientRect().height;
          return { status, edit, statusLabel: node.querySelector('.status-pill').innerText, editLabel: node.querySelector('.btn-ghost').innerText };
        });
        if (Math.round(headerControlHeights.status) !== 24 || Math.round(headerControlHeights.edit) !== 40) throw new Error(`Notifications status/Edit controls do not follow the design system sizes (pill 24px, Edit 40px) in ${locale.lang}/${viewport.name}: ${JSON.stringify(headerControlHeights)}`);
        await page.screenshot({ path: path.join(output, `production-notifications-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await page.screenshot({ path: path.join(output, `production-rich-notifications-${locale.lang}-${viewport.name}.png`), fullPage: true });
        if ((await compReadRow.innerText()).includes(locale.lang === 'ja' ? '自動' : 'Automatic') || (await compReadRow.innerText()).includes(locale.lang === 'ja' ? '追加' : 'Additional')) throw new Error(`read mode exposes internal WFA provenance labels in ${locale.lang}`);
        await record(page, '/bot/admin/projects?tab=notifications', locale.lang, viewport.name, 'routing and WFA recipients', 'one compact Task Type → Forum → effective-recipient summary row; no synthetic Notification Preview');

        // Forum settings page: the notifications tab links to it, it saves the
        // Task Type → forum mapping, and it offers the Bot auto-create action.
        // The status → role mapping (and with it the WFA destination) moved to
        // the Bot settings page in the redesign and is verified there below.
        await fixture(page, 'forum-settings');
        const forumLink = page.getByRole('link', { name: locale.lang === 'ja' ? 'フォーラム設定を開く' : 'Open forum settings', exact: true });
        if (await forumLink.count() !== 1) throw new Error(`Notifications tab should expose one forum settings entry in ${locale.lang}`);
        await forumLink.click();
        await page.waitForLoadState('networkidle');
        if (!page.url().includes('/bot/admin/forum?') || !page.url().includes('project=reviewer-production')) {
          throw new Error(`Forum settings entry point did not open the Production page in ${locale.lang}: ${page.url()}`);
        }
        const forumForm = page.locator('form.section-stack');
        if (await forumForm.count() !== 1) throw new Error(`Forum settings form missing in ${locale.lang}`);
        const forumHeadings = (await page.locator('form.section-stack > section.section-card > h2').allTextContents()).map(text => text.trim());
        if (JSON.stringify(forumHeadings) !== JSON.stringify(locale.forumHeadings)) {
          throw new Error(`Forum settings sections are not the expected ${locale.lang} headings: ${JSON.stringify(forumHeadings)}`);
        }
        if (await page.locator('form.section-stack select[name="tag_id"]').count() || await page.locator('form.section-stack input[name="tag_forum"]').count()) {
          throw new Error(`Forum settings still renders tag assignment inputs in ${locale.lang}`);
        }
        if (await page.locator('#forum-guild').inputValue() !== guildID) throw new Error(`Forum settings did not load the Production Discord server in ${locale.lang}`);
        // The status -> role mapping moved to the Bot settings page in the
        // redesign; the forum page must not render status rows any more.
        if (await page.locator('form.section-stack input[name="st_id"], form.section-stack select[name="st_role"]').count()) throw new Error(`Forum settings still renders the moved status role rows in ${locale.lang}`);
        const forumTaskTypeRows = forumForm.locator('tbody tr').filter({ has: page.locator('select[name="tt_forum"]') });
        if (await forumTaskTypeRows.count() !== 5) throw new Error(`Forum settings Task Type rows are not the five Kitsu Task Types in ${locale.lang}`);
        if (await forumForm.locator('input[name="tt_create"]').count() !== 5) throw new Error(`Forum settings Task Type rows do not each carry their create checkbox in ${locale.lang}`);
        // The label cell holds the row's create checkbox before the Task Type
        // name, and a regex hasText sees the raw cell text, so it starts with
        // the whitespace after the checkbox.
        const forumRow = label => forumTaskTypeRows.filter({ has: page.locator('td', { hasText: new RegExp(`^\\s*${label}\\s*$`) }) });
        const compForumSelect = forumRow('Compositing').locator('select[name="tt_forum"]');
        if (await compForumSelect.inputValue() !== '66666666666666661') throw new Error(`Forum settings lost the saved Compositing forum in ${locale.lang}`);
        const forumOptions = await compForumSelect.locator('option').evaluateAll(nodes => nodes.map(node => node.value));
        if (JSON.stringify(forumOptions) !== JSON.stringify(['', '66666666666666661', '66666666666666662', '66666666666666663', '66666666666666664'])) {
          throw new Error(`Forum settings Task Type select does not offer the live Discord forums in ${locale.lang}: ${JSON.stringify(forumOptions)}`);
        }
        const forumOptionLabels = await compForumSelect.locator('option').evaluateAll(nodes => nodes.map(node => node.textContent));
        if (!forumOptionLabels.includes('storyboard')) throw new Error(`Forum settings Task Type select does not label the live Discord forums in ${locale.lang}: ${JSON.stringify(forumOptionLabels)}`);
        const autoCreate = forumForm.locator('button[name="action"][value="create_forums"]');
        if (await autoCreate.count() !== 1 || !(await autoCreate.isVisible()) || !(await autoCreate.isEnabled())) {
          throw new Error(`Forum settings auto-create action is missing or disabled in ${locale.lang}`);
        }
        const forumSaveButton = forumForm.locator('button[type="submit"]:not([name="action"])');
        if (await forumSaveButton.count() !== 1 || !(await forumSaveButton.isVisible())) throw new Error(`Forum settings Save action is missing in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `forum-settings-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/forum?project=reviewer-production', locale.lang, viewport.name, 'forum settings', 'Task Type → forum section only, with the server field, Save and Bot auto-create; the status → role mapping lives on the Bot settings page; the tag mapping is derived from the forum tag names on save');

        // Assign the unrouted Animation row to the storyboard forum, whose
        // tags do not use the standard names. The save is refused, naming the
        // storyboard forum and the missing role tag, and the form still has no
        // tag assignment inputs. Re-point Animation to the animation forum,
        // whose tags use the standard names, save, then reload to prove the
        // derived mapping and the WFA status destination came back from
        // storage.
        await forumRow('Animation').locator('select[name="tt_forum"]').selectOption('66666666666666664');
        expectedForumTagRefusal = { active: true, responseCount: 0, console400Messages: [] };
        const refusedSave = page.waitForResponse(response => response.request().method() === 'POST' && new URL(response.request().url()).pathname === '/bot/admin/forum');
        // The 400 body is a full document, so the response is followed by a
        // navigation. waitForLoadState('load') returns at once because the
        // current document is already loaded, so wait for that navigation.
        const refusalNavigation = page.waitForNavigation({ waitUntil: 'load' });
        await page.locator('form.section-stack').locator('button[type="submit"]:not([name="action"])').click({ noWaitAfter: true });
        const refusal = await refusedSave;
        if (refusal.status() !== 400 || expectedForumTagRefusal.responseCount !== 1) {
          throw new Error(`the first forum save was expected to be refused for the storyboard forum's missing tags in ${locale.lang}: HTTP ${refusal.status()}`);
        }
        await refusalNavigation;
        const refusalBody = await page.locator('body').innerText();
        const refusalNeedle = locale.lang === 'ja' ? 'のタグがありません。' : 'has no tag for the role';
        if (!refusalBody.includes('storyboard') || !refusalBody.includes(refusalNeedle)) {
          throw new Error(`the refused forum save did not name the storyboard forum's missing tag in ${locale.lang}: ${JSON.stringify(refusalBody.slice(0, 400))}`);
        }
        if (await page.locator('form.section-stack select[name="tag_id"]').count() || await page.locator('form.section-stack input[name="tag_forum"]').count()) {
          throw new Error(`the refused forum save re-rendered tag assignment inputs in ${locale.lang}`);
        }
        // Wait for the saved page to finish loading, not just commit: a reload
        // issued before then reloads the previous history entry, which is the
        // refused POST, and resubmits it.
        const routingNavigation = page.waitForURL(url => url.pathname === '/bot/admin/forum' && url.searchParams.get('msg') === 'saved', { waitUntil: 'load', timeout: 15000 });
        await forumRow('Animation').locator('select[name="tt_forum"]').selectOption('66666666666666662');
        await page.locator('form.section-stack').locator('button[type="submit"]:not([name="action"])').click({ noWaitAfter: true });
        try {
          await routingNavigation;
        } catch (error) {
          const rejection = (await page.locator('body').innerText()).split('\n').map(line => line.trim()).filter(Boolean);
          const settingsStart = rejection.findIndex(line => line === (locale.lang === 'ja' ? 'Discordサーバー' : 'Discord server'));
          throw new Error(`Forum settings refused the Task Type → forum save in ${locale.lang}: ${rejection.slice(Math.max(0, settingsStart - 8), settingsStart).join(' | ')}`);
        }
        if (expectedForumTagRefusal.console400Messages.length > 1) errors.push(...expectedForumTagRefusal.console400Messages.slice(1));
        expectedForumTagRefusal.active = false;
        const reloadResponse = await page.reload({ waitUntil: 'networkidle' });
        if (reloadResponse.request().method() !== 'GET' || new URL(reloadResponse.url()).searchParams.get('msg') !== 'saved') {
          throw new Error(`Forum settings reload did not return to the saved page in ${locale.lang}: ${reloadResponse.request().method()} ${reloadResponse.url()}`);
        }
        if (await forumRow('Animation').locator('select[name="tt_forum"]').inputValue() !== '66666666666666662') {
          throw new Error(`Forum settings did not persist the Animation forum mapping in ${locale.lang}`);
        }
        // The WFA destination is a status role, and the redesign moved the
        // status -> role section to the Bot settings page. The forum save
        // above must have carried the saved roles over untouched, and the
        // section there must list the live Kitsu statuses: status-wip exists
        // only in the live list, never in the saved-status fallback, so its
        // row proves the status lister used the runtime token against the
        // synthetic Kitsu service.
        const forumSavedHref = page.url();
        await page.goto(`${base}/bot/admin/bot/statuses?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        if (await page.locator('[data-role-box="wfa"] [data-role-chip="status-wfa"]').count() !== 1) throw new Error(`Bot settings did not keep the Waiting For Approval WFA destination in ${locale.lang}`);
        if (await page.locator('[data-role-tray] select').count() !== 0) throw new Error(`Bot settings unassigned tray must not render per-status selects in ${locale.lang}`);
        if (!(await page.locator('input[name="srole_id"][value="status-wip"]').count())) throw new Error(`Bot settings fell back to saved statuses instead of the live Kitsu status list in ${locale.lang}`);
        await page.goto(forumSavedHref, { waitUntil: 'networkidle' });
        await page.screenshot({ path: path.join(output, `forum-settings-saved-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/forum?project=reviewer-production&msg=saved', locale.lang, viewport.name, 'saved Task Type → forum and WFA destination', 'the Animation → storyboard assignment was refused because the storyboard forum lacks the standard trigger tags, then Animation → animation saved the derived tag mapping; the WFA status destination survived on the Bot settings page, where the status → role section now lives');
        // Zero-touch setup: from an untouched forum setup, ticking every Task
        // Type row and pressing the Bot auto-create button once seeds one
        // route per Kitsu Task Type, creates a forum with the role tags under
        // the Production's Discord category and saves the template status
        // roles.
        await fixture(page, 'forum-zero-touch');
        const zeroTouchURL = new URL(page.url());
        zeroTouchURL.searchParams.delete('msg');
        await page.goto(zeroTouchURL.href, { waitUntil: 'networkidle' });
        const zeroTouchNavigation = page.waitForURL(url => url.pathname === '/bot/admin/forum' && url.searchParams.get('msg') === 'forums_created', { waitUntil: 'load', timeout: 15000 });
        // The create button acts on the ticked rows only, so the untouched
        // setup ticks the Task Types whose forums the press should create.
        const zeroTouchBoxes = page.locator('form.section-stack input[name="tt_create"]');
        if (await zeroTouchBoxes.count() !== 5) throw new Error(`the untouched forum setup does not list a create checkbox per Task Type in ${locale.lang}: ${await zeroTouchBoxes.count()}`);
        for (const box of await zeroTouchBoxes.all()) await box.check();
        await page.locator('form.section-stack').locator('button[name="action"][value="create_forums"]').click({ noWaitAfter: true });
        try {
          await zeroTouchNavigation;
        } catch (error) {
          const refusal = (await page.locator('body').innerText()).split('\n').map(line => line.trim()).filter(Boolean).join(' | ');
          throw new Error(`the zero-touch auto-create was refused in ${locale.lang}: ${refusal}`);
        }
        const routedSelects = await page.locator('select[name="tt_forum"]').evaluateAll(nodes => nodes.map(node => node.value));
        if (routedSelects.some(value => !value)) throw new Error(`the Bot auto-create left a Task Type unrouted in ${locale.lang}: ${JSON.stringify(routedSelects)}`);
        const zeroTouchReload = await page.reload({ waitUntil: 'networkidle' });
        if (new URL(zeroTouchReload.url()).searchParams.get('msg') !== 'forums_created') throw new Error(`zero-touch reload lost the success state in ${locale.lang}: ${zeroTouchReload.url()}`);
        const persistedSelects = await page.locator('select[name="tt_forum"]').evaluateAll(nodes => nodes.map(node => node.value));
        if (JSON.stringify(persistedSelects) !== JSON.stringify(routedSelects)) throw new Error(`zero-touch state did not survive a reload in ${locale.lang}: ${JSON.stringify(persistedSelects)}`);
        await page.screenshot({ path: path.join(output, `forum-zero-touch-${locale.lang}-${viewport.name}.png`), fullPage: true });
        // The auto-create also fills the template status roles; since the
        // redesign they are edited on the Bot settings page, so that is
        // where the pre-fill is verified.
        await page.goto(`${base}/bot/admin/bot/statuses?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        for (const [statusID, role] of [['status-wfa', 'wfa'], ['status-retake', 'retake'], ['status-done', 'done']]) {
          if (await page.locator(`[data-role-box="${role}"] [data-role-chip="${statusID}"]`).count() !== 1) throw new Error(`Bot settings did not pre-fill the ${statusID} template role in ${locale.lang}`);
          // Choosing a status in the box selects it; there is no separate add
          // button any more.
          if (await page.locator(`[data-role-box="${role}"] select[data-role-add-select]`).count() !== 1 || await page.locator(`[data-role-box="${role}"] button[data-role-add]`).count() !== 0) throw new Error(`Bot settings missing the selection-only add control for ${role} in ${locale.lang}`);
        }
        await record(page, '/bot/admin/forum?project=reviewer-production&msg=forums_created', locale.lang, viewport.name, 'zero-touch forum setup', 'one press of the Bot auto-create button, with every Task Type row ticked, created a forum with tags per Task Type, applied the template status roles (verified on the Bot settings page) and saved');
        // Put the seeded routing back for the Notifications checks that follow.
        await fixture(page, 'restore-routing');

        await gotoProduction(page, locale, 'notifications', '&edit_routing=1');
        const routingFormCount = await page.locator('[data-current-routing-form]').count();
        const routingFormText = routingFormCount === 1 ? await page.locator('[data-current-routing-form]').innerText() : '';
        if (routingFormCount !== 1 || !routingFormText.includes(locale.lang === 'ja' ? '適用' : 'Apply')) {
          throw new Error(`explicit Notifications edit mode did not render the reviewer form in ${locale.lang}: count=${routingFormCount}, text=${JSON.stringify(routingFormText)}, url=${page.url()}`);
        }
        const editForm = page.locator('[data-current-routing-form]');
        if (!(await editForm.locator('[data-apply-submit]').isDisabled()) || !(await editForm.locator('[data-pending-status]').innerText()).includes(locale.lang === 'ja' ? '変更はありません' : 'No pending changes')) {
          throw new Error(`Notifications Apply is not disabled with a clean pending state in ${locale.lang}: disabled=${await editForm.locator('[data-apply-submit]').isDisabled()} status=${JSON.stringify(await editForm.locator('[data-pending-status]').innerText())} noPending=${JSON.stringify(await editForm.getAttribute('data-no-pending'))} rows=${await editForm.locator('[data-routing-row]').count()}`);
        }
        const panel = page.locator('#production-wfa-detail-panel');
        const initialEditState = {
          selectedRoutes: await editForm.locator('[data-routing-row].selected').count(),
          panelVisible: await panel.isVisible(),
          legacyCardWrappers: await page.locator('.production-routing-editor.section-card,.production-routing-editor.glass').count(),
          panelHidden: await panel.getAttribute('hidden'),
        };
        if (initialEditState.selectedRoutes !== 0 || initialEditState.panelVisible || initialEditState.legacyCardWrappers !== 0) {
          throw new Error(`Notifications edit must open with only forum rows and no selected WFA detail in ${locale.lang}: ${JSON.stringify(initialEditState)}`);
        }
        const editorStructure = await editForm.evaluate(form => ({
          routeCount: form.querySelectorAll('[data-routing-row]').length,
          forumColumn: [...form.querySelectorAll('thead th')].map(th => th.textContent.trim()).join('|'),
          eachRouteHasForumChannel: [...form.querySelectorAll('[data-routing-row]')].every(row => (row.children[1]?.textContent || '').trim().startsWith('#')),
          panelAfterTable: !!(form.querySelector('table') && document.getElementById('production-wfa-detail-panel') && (form.querySelector('table').compareDocumentPosition(document.getElementById('production-wfa-detail-panel')) & Node.DOCUMENT_POSITION_FOLLOWING)),
          laneControls: form.querySelectorAll('[data-destination-control],[data-new-channel-name],[data-routing-add],[data-routing-remove],.routing-row-menu').length,
          detailHasRouteControls: !!document.querySelector('#production-wfa-detail-panel [data-destination-control], #production-wfa-detail-panel [data-new-channel-name]'),
        }));
        if (!editorStructure.routeCount || !editorStructure.eachRouteHasForumChannel || !editorStructure.panelAfterTable || editorStructure.laneControls !== 0 || editorStructure.detailHasRouteControls) {
          throw new Error(`Notifications editor is not a forum-only Task Type table with a shared WFA detail in ${locale.lang}: ${JSON.stringify(editorStructure)}`);
        }
        if (viewport.name === 'mobile') {
          const routingTableOverflow = await editForm.locator('.wizard-plan-table').evaluate(node => ({ client: node.clientWidth, scroll: node.scrollWidth, tableClient: node.querySelector('table').clientWidth, tableScroll: node.querySelector('table').scrollWidth }));
          if (routingTableOverflow.scroll > routingTableOverflow.client + 1 || routingTableOverflow.tableScroll > routingTableOverflow.tableClient + 1) throw new Error(`Notifications editor has an internal horizontal scroller on mobile in ${locale.lang}: ${JSON.stringify(routingTableOverflow)}`);
        }
        await page.screenshot({ path: path.join(output, `production-notifications-edit-initial-${locale.lang}-${viewport.name}.png`), fullPage: true });
        const automaticPanel = panel.locator('[data-wfa-automatic]');
        const selectedRouteForWFA = editForm.locator('[data-routing-row][data-task-type="task-comp"]');
        if (await selectedRouteForWFA.getAttribute('aria-selected') !== 'false' || await panel.isVisible()) throw new Error(`routing editor should begin with no row selected in ${locale.lang}/${viewport.name}`);
        const channelCell = selectedRouteForWFA.locator('td').nth(0);
        const channelCellBox = await channelCell.boundingBox();
        if (!channelCellBox || channelCellBox.width < 12) throw new Error(`forum cell has no non-interactive hit area in ${locale.lang}/${viewport.name}`);
        await channelCell.click({ position: { x: channelCellBox.width - 4, y: channelCellBox.height / 2 } });
        if (!(await panel.isVisible()) || await panel.locator('[data-wfa-title]').innerText() !== 'Compositing') throw new Error(`Task Type row click did not open the WFA detail panel in ${locale.lang}`);
        if (await selectedRouteForWFA.getAttribute('aria-selected') !== 'true' || await selectedRouteForWFA.getAttribute('aria-expanded') !== 'true') throw new Error(`clicking the non-interactive forum cell did not expose selected/expanded state in ${locale.lang}`);
        const animationRowForKeyboard = editForm.locator('[data-routing-row][data-task-type="task-animation"]');
        await animationRowForKeyboard.focus();
        await page.keyboard.press('Enter');
        if (!(await panel.locator('[data-wfa-title]').innerText()).includes('Animation') || await animationRowForKeyboard.getAttribute('aria-selected') !== 'true') throw new Error(`Enter did not select the focused routing row in ${locale.lang}`);
        await selectedRouteForWFA.locator('[data-select-task]').click();
        const animationActionCell = animationRowForKeyboard.locator('td').last();
        const animationActionBox = await animationActionCell.boundingBox();
        if (!animationActionBox || animationActionBox.width < 8) throw new Error(`route cell has no empty row surface in ${locale.lang}/${viewport.name}`);
        await animationActionCell.click({ position: { x: 2, y: animationActionBox.height / 2 } });
        if (!(await panel.locator('[data-wfa-title]').innerText()).includes('Animation')) throw new Error(`blank route cell did not select its WFA detail in ${locale.lang}`);
        await selectedRouteForWFA.locator('[data-select-task]').click();
        if (!(await panel.locator('[data-wfa-title]').innerText()).includes('Compositing')) throw new Error(`Task Type selection button stopped selecting its own route in ${locale.lang}`);
        await selectedRouteForWFA.focus();
        await page.keyboard.press(' ');
        if (await selectedRouteForWFA.getAttribute('aria-selected') !== 'true') throw new Error(`Space did not select the focused routing row in ${locale.lang}`);
        const selectedRouteStyle = await selectedRouteForWFA.evaluate(node => ({
          rowBoxShadow: getComputedStyle(node).boxShadow,
          cellBackground: getComputedStyle(node.children[0]).backgroundColor,
          boxShadow: getComputedStyle(node.children[0]).boxShadow,
          outline: getComputedStyle(node.children[0]).outlineStyle,
          expanded: node.querySelector('[data-select-task]').getAttribute('aria-expanded'),
          pressed: node.querySelector('[data-select-task]').getAttribute('aria-pressed'),
          indicatorTransform: getComputedStyle(node.querySelector('.routing-expand-indicator')).transform,
        }));
        if (selectedRouteStyle.cellBackground !== 'rgba(0, 0, 0, 0)' || selectedRouteStyle.rowBoxShadow !== 'none' || selectedRouteStyle.boxShadow !== 'none' || selectedRouteStyle.outline !== 'none' || selectedRouteStyle.expanded !== 'true' || selectedRouteStyle.pressed !== 'true') throw new Error(`Selected Task Type should use a restrained no-fill state with an accessible selected/expanded marker in ${locale.lang}: ${JSON.stringify(selectedRouteStyle)}`);
        if (await automaticPanel.locator('input,button,select').count()) throw new Error('Automatic WFA recipients are editable');
        if (await panel.locator('[data-destination-control], [data-new-channel-name]').count()) throw new Error('WFA detail panel contains routing controls');
        const recipientSeparation = await panel.evaluate(node => {
          const automatic = getComputedStyle(node.querySelector('[data-wfa-automatic]'));
          const additional = getComputedStyle(node.querySelector('[data-wfa-additional]'));
          const automaticBox = node.querySelector('[data-wfa-automatic]').getBoundingClientRect();
          const additionalBox = node.querySelector('[data-wfa-additional]').getBoundingClientRect();
          return {
            automaticTop: automatic.borderTopWidth, automaticBottom: automatic.borderBottomWidth,
            additionalTop: additional.borderTopWidth, additionalTopStyle: additional.borderTopStyle,
            additionalBottom: additional.borderBottomWidth, additionalMarginTop: additional.marginTop,
            additionalPaddingTop: additional.paddingTop, rowGap: getComputedStyle(node).rowGap,
            gap: additionalBox.top - automaticBox.bottom,
          };
        });
        if (recipientSeparation.automaticTop !== '0px' || recipientSeparation.automaticBottom !== '0px' || recipientSeparation.additionalTop !== '1px' || recipientSeparation.additionalTopStyle !== 'solid' || recipientSeparation.additionalBottom !== '0px' || recipientSeparation.additionalMarginTop !== '4px' || recipientSeparation.additionalPaddingTop !== '12px' || recipientSeparation.gap < 4) {
          throw new Error(`WFA Automatic/Additional rows need one subtle readable separator without doubled borders in ${locale.lang}: ${JSON.stringify(recipientSeparation)}`);
        }
        const detailPlacement = await editForm.evaluate(form => {
          const table = form.querySelector('table').getBoundingClientRect();
          const detail = document.getElementById('production-wfa-detail-panel').getBoundingClientRect();
          const actions = form.querySelector('.production-routing-editor-actions').getBoundingClientRect();
          const automatic = document.querySelector('#production-wfa-detail-panel [data-wfa-automatic]').getBoundingClientRect();
          const additional = document.querySelector('#production-wfa-detail-panel [data-wfa-additional]').getBoundingClientRect();
          return { detailAfterTable: detail.top - table.bottom, actionsAfterDetail: actions.top - detail.bottom,
            automaticLeft: automatic.left, additionalLeft: additional.left };
        });
        if (detailPlacement.detailAfterTable < 8 || detailPlacement.actionsAfterDetail < 8 || Math.abs(detailPlacement.automaticLeft - detailPlacement.additionalLeft) > 2) throw new Error(`WFA detail spacing/alignment is incorrect in ${locale.lang}: ${JSON.stringify(detailPlacement)}`);
        await panel.screenshot({ path: path.join(output, `production-notifications-wfa-selected-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await editForm.locator('[data-select-task]').filter({ hasText: 'Animation' }).click();
        if (!(await editForm.locator('[data-wfa-title]').innerText()).includes('Animation') || !(await automaticPanel.innerText()).includes(animationAutomatic[0])) {
          throw new Error(`selecting a route did not select its matching Automatic WFA summary in ${locale.lang}`);
        }
        if (!await panel.isVisible()) throw new Error('selecting another Task Type hid the shared WFA detail');
        await page.screenshot({ path: path.join(output, `production-notifications-wfa-animation-selected-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await editForm.locator('[data-select-task]').filter({ hasText: 'Compositing' }).click();
        await assertAutomatic(page, locale, compositingAutomatic);

        await editForm.locator('[data-wfa-add-target]').click();
        const addModal = page.locator('[data-wfa-add-modal]');
        const addModalTheme = await addModal.evaluate(node => {
          const style = getComputedStyle(node);
          const control = node.querySelector('[role="combobox"]');
          const controlStyle = getComputedStyle(control);
          const heading = node.querySelector('h4').getBoundingClientRect();
          const formStart = node.querySelector('label').getBoundingClientRect();
          const actions = [...node.querySelector('.button-row').children].map(child => child.getBoundingClientRect());
          return { colorScheme: style.colorScheme, background: style.backgroundColor, controlBackground: controlStyle.backgroundColor,
            controlExists: !!control, headingTop: heading.top, firstFieldTop: formStart.top,
            actionTops: actions.map(rect => rect.top), actionLefts: actions.map(rect => rect.left) };
        });
        if (addModalTheme.colorScheme !== 'dark' || addModalTheme.background === 'rgb(255, 255, 255)' || !addModalTheme.controlExists || addModalTheme.controlBackground === 'rgb(255, 255, 255)' || addModalTheme.headingTop > addModalTheme.firstFieldTop || addModalTheme.actionTops.length !== 2 || Math.abs(addModalTheme.actionTops[0] - addModalTheme.actionTops[1]) > 1 || addModalTheme.actionLefts[0] >= addModalTheme.actionLefts[1]) {
          throw new Error(`Add recipient dialog surface/form/actions are not a dark, ordered, horizontal layout in ${locale.lang}: ${JSON.stringify(addModalTheme)}`);
        }
        const candidateUsers = addModal.locator('[data-wfa-user-id]');
        for (const blocked of ['22222222222222232', '22222222222222233', '22222222222222235']) {
          if (await candidateUsers.locator(`option[value="${blocked}"]`).count()) throw new Error(`ineligible User Override ${blocked} is selectable`);
        }
        if (!(await candidateUsers.locator('option[value="22222222222222234"]').count())) throw new Error('linked Team Guild member is unavailable as an override');
        const candidateRoles = addModal.locator('[data-wfa-role-id]');
        if (!(await candidateRoles.locator('option[value="33333333333333331"]').count())) throw new Error('mentionable Guild Role is not selectable');
        if (await candidateRoles.locator(`option[value="${guildID}"]`).count()) throw new Error('@everyone must never appear in the custom role picker');
        const disabledNonMentionable = candidateRoles.locator('option[value="33333333333333332"]');
        if (!(await disabledNonMentionable.count()) || !(await disabledNonMentionable.isDisabled())) throw new Error('non-mentionable Guild Role must remain visible but unavailable without destination Bot permission');
        const recipientUserCombo = addModal.locator('[data-wfa-user-combobox]');
        const userListbox = addModal.locator('[data-wfa-user-listbox]');
        if (!(await recipientUserCombo.isVisible()) || await candidateUsers.isVisible()) throw new Error('Add recipient user chooser must use a visible KitsuSync combobox and hidden native value control');
        await page.screenshot({ path: path.join(output, `production-notifications-add-recipient-users-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await recipientUserCombo.click();
        if (!(await userListbox.isVisible()) || await recipientUserCombo.getAttribute('aria-expanded') !== 'true') throw new Error('Add recipient user listbox did not open from the accessible combobox');
        if (!(await userListbox.evaluate(node => !!node.closest('dialog[data-wfa-add-modal]')))) throw new Error('Add recipient listbox must remain in the native dialog top layer');
        const listboxTheme = await userListbox.evaluate(node => {
          const style = getComputedStyle(node);
          const option = node.querySelector('[role="option"]');
          const optionStyle = getComputedStyle(option);
          const list = node.getBoundingClientRect();
          const combo = document.querySelector(`[aria-controls="${node.id}"]`).getBoundingClientRect();
          return { background: style.backgroundColor, position: style.position, top: list.top, bottom: list.bottom, left: list.left, width: list.width,
            comboTop: combo.top, comboBottom: combo.bottom, comboLeft: combo.left, comboWidth: combo.width, viewportHeight: innerHeight,
            color: style.color, optionBackground: optionStyle.backgroundColor, optionColor: optionStyle.color,
            disabled: [...node.querySelectorAll('[aria-disabled="true"]')].map(item => ({ color: getComputedStyle(item).color, background: getComputedStyle(item).backgroundColor, cursor: getComputedStyle(item).cursor })) };
        });
        const belowCombo = Math.abs(listboxTheme.top - (listboxTheme.comboBottom + 4)) <= 1;
        const aboveCombo = listboxTheme.bottom <= listboxTheme.comboTop - 3;
        if (listboxTheme.background !== 'rgb(13, 13, 15)' || listboxTheme.position !== 'fixed' || listboxTheme.top < 0 || listboxTheme.bottom > listboxTheme.viewportHeight + 1 || Math.abs(listboxTheme.left - listboxTheme.comboLeft) > 1 || Math.abs(listboxTheme.width - listboxTheme.comboWidth) > 1 || (!belowCombo && !aboveCombo) || listboxTheme.color === 'rgba(0, 0, 0, 0)' || listboxTheme.optionBackground === 'rgb(255, 255, 255)') throw new Error(`Add recipient open option list is clipped, translucent, or not aligned to its control in ${locale.lang}: ${JSON.stringify(listboxTheme)}`);
        if (listboxTheme.disabled.some(option => option.color === 'rgba(0, 0, 0, 0)' || option.background === 'rgb(255, 255, 255)' || option.cursor !== 'not-allowed')) throw new Error(`Disabled recipient choices are not readable or clearly disabled in ${locale.lang}: ${JSON.stringify(listboxTheme.disabled)}`);
        await page.screenshot({ path: path.join(output, `production-notifications-add-recipient-listbox-open-${locale.lang}-${viewport.name}.png`), fullPage: false });
        if (!(await userListbox.isVisible())) throw new Error('Capturing the open Add recipient selector must not close it');
        await userListbox.locator('[data-wfa-option-value="22222222222222223"]').click();
        if (await candidateUsers.inputValue() !== '22222222222222223' || await recipientUserCombo.getAttribute('aria-expanded') !== 'false') throw new Error('Choosing a linked User did not update the preserved recipient value control');
        await addModal.locator('[data-wfa-add-confirm]').click();
        const stagedInstruction = locale.lang === 'ja' ? '変更はまだ保存されていません' : 'Changes are pending; click Apply below to save.';
        const stagedUserStatus = await editForm.locator('[data-pending-status]').innerText();
        const stagedUserApplyDisabled = await editForm.locator('[data-apply-submit]').isDisabled();
        if (!stagedUserStatus.includes(stagedInstruction) || stagedUserApplyDisabled) throw new Error(`modal Add did not clearly stage the User and enable the single Apply save in ${locale.lang}: status=${stagedUserStatus} disabled=${stagedUserApplyDisabled}`);
        await editForm.locator('[data-wfa-add-target]').click();
        await addModal.locator('#wfa-role-tab').click();
        if (!(await addModal.locator('[data-wfa-role-combobox]').isVisible())) throw new Error('explicit Roles mode did not reveal the eligible Discord Role picker');
        await page.screenshot({ path: path.join(output, `production-notifications-add-recipient-roles-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await addModal.locator('[data-wfa-role-combobox]').click();
        await page.screenshot({ path: path.join(output, `production-notifications-add-recipient-roles-open-${locale.lang}-${viewport.name}.png`), fullPage: false });
        await addModal.locator('[data-wfa-role-listbox] [data-wfa-option-value="33333333333333333"]').click();
        if (await candidateRoles.inputValue() !== '33333333333333333') throw new Error('Choosing a mentionable Role did not update the preserved recipient value control');
        await addModal.locator('[data-wfa-add-confirm]').click();
        const stagedRoleStatus = await editForm.locator('[data-pending-status]').innerText();
        const stagedRoleApplyDisabled = await editForm.locator('[data-apply-submit]').isDisabled();
        if (!stagedRoleStatus.includes(stagedInstruction) || stagedRoleApplyDisabled) throw new Error(`modal Add did not clearly stage the Role and enable the single Apply save in ${locale.lang}: status=${stagedRoleStatus} disabled=${stagedRoleApplyDisabled}`);
        await editForm.locator('[data-wfa-add-target]').click();
        await addModal.waitFor({ state: 'visible' });
        await addModal.locator('#wfa-user-tab').click();
        await addModal.locator('[data-recipient-panel="user"]').waitFor({ state: 'visible' });
        const combo = addModal.locator('[data-wfa-user-combobox]');
        // The dialog is opened by the click above; modal focus can only land once it is actually open.
        await addModal.evaluate(node => node.open || node.showModal());
        await combo.focus();
        await page.keyboard.press('Space');
        if ((await combo.getAttribute('aria-expanded')) !== 'true') {
          throw new Error(`Keyboard activation did not open the Add recipient listbox: expanded=${await combo.getAttribute('aria-expanded')} active=${await page.evaluate(() => document.activeElement?.getAttribute('data-wfa-user-combobox') !== null)}`);
        }
        if (!(await userListbox.isVisible())) throw new Error('Add recipient listbox is expanded but not visible');
        await page.keyboard.press('Escape');
        if (await userListbox.isVisible() || await addModal.locator('[data-wfa-user-combobox]').getAttribute('aria-expanded') !== 'false') throw new Error('Escape did not close the Add recipient listbox');
        if (await addModal.isVisible()) await addModal.locator('[data-wfa-add-cancel]').click();
        const additionalPanel = editForm.locator('[data-wfa-additional]');
        const additionalText = await additionalPanel.innerText();
        if (!additionalText.includes('Guild Nick Override') || !additionalText.includes('Artist Global') || !additionalText.includes('@Reviewers')) throw new Error(`Additional User/Role overrides were not presented together in ${locale.lang}`);
        if (await additionalPanel.locator('[data-wfa-remove-target]').count() !== 5) throw new Error('two staged additions and three existing targets were not all present');

        const animationRouteRow = editForm.locator('[data-routing-row][data-task-type="task-animation"]');
        await animationRouteRow.locator('[data-select-task]').click();
        if (await additionalPanel.locator('[data-wfa-remove-target]').count() !== 1) throw new Error('existing Animation route did not expose its seeded Reviewer target for pending-removal coverage');
        await additionalPanel.locator('[data-wfa-remove-target]').click();
        if (await additionalPanel.locator('[data-wfa-remove-target]').count() !== 0) throw new Error('staged reviewer-target removal was not reflected in the detail list');
        await page.screenshot({ path: path.join(output, `production-notifications-pending-removal-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await editForm.locator('[data-routing-row][data-task-type="task-comp"] [data-select-task]').click();

        let submittedApply = null;
        expectedStaleApply = { active: true, requestSeen: false, responseCount: 0, responseStatus: null, console409Messages: [] };
        const applyEndpoint = new URL('/bot/admin/projects?apply_notifications=1', base).href;
        await page.route(applyEndpoint, async route => {
          if (!expectedStaleApply?.active || !isNotificationsApplyRequest(route.request()) || expectedStaleApply.requestSeen) {
            errors.push('Unexpected or duplicate Notifications Apply request during stale-edit interception');
            await route.continue();
            return;
          }
          expectedStaleApply.requestSeen = true;
          submittedApply = route.request().postDataJSON();
          await route.fulfill({ status: 409, contentType: 'application/json', body: '{"error":"stale_edit"}' });
        });
        const urlBeforeApply = page.url();
        const staleApplyResponsePromise = page.waitForResponse(response => isNotificationsApplyRequest(response.request()));
        await editForm.locator('[data-apply-submit]').click();
        const staleApplyResponse = await staleApplyResponsePromise;
        if (staleApplyResponse.status() !== 409 || expectedStaleApply.responseCount !== 1 || expectedStaleApply.responseStatus !== 409) {
          throw new Error(`Stale Notifications Apply did not produce exactly one expected HTTP 409 in ${locale.lang}: status=${staleApplyResponse.status()} tracked=${expectedStaleApply.responseCount}`);
        }
        if (!submittedApply || !Array.isArray(submittedApply.reviewer_changes) || Object.prototype.hasOwnProperty.call(submittedApply, 'routes')) {
          throw new Error(`Apply did not send a reviewer-only payload in ${locale.lang}: ${JSON.stringify(submittedApply)}`);
        }
        const compReviewerDelta = submittedApply.reviewer_changes.find(change => change.task_type_id === 'task-comp');
        if (!compReviewerDelta || !compReviewerDelta.add_user_ids.includes('22222222222222223') || !compReviewerDelta.add_role_ids.includes('33333333333333333')) {
          throw new Error('the single Apply request did not include the staged User and Role additions for Compositing');
        }
        const animationReviewerDelta = submittedApply.reviewer_changes.find(change => change.task_type_id === 'task-animation');
        if (!animationReviewerDelta || !animationReviewerDelta.remove_role_ids.includes('33333333333333331')) {
          throw new Error('the single Apply request did not include the staged Reviewer Role removal for Animation');
        }
        const staleMessage = locale.lang === 'ja' ? '別の編集が保存されました' : 'Another edit was saved';
        await page.waitForFunction(({ selector, expected }) => document.querySelector(selector)?.textContent.includes(expected), {
          selector: '[data-apply-message]',
          expected: staleMessage,
        }, { timeout: 5000 });
        if (page.url() !== urlBeforeApply) throw new Error(`HTTP 409 navigated away from the pending editor in ${locale.lang}`);
        const preservedTargets = await additionalPanel.innerText();
        for (const expected of ['Guild Nick Override', 'Artist Global', '@Reviewers', 'Departmentless Global', '@Review Leads']) {
          if (!preservedTargets.includes(expected)) throw new Error(`HTTP 409 discarded pending User/Role target ${expected} in ${locale.lang}`);
        }
        if (expectedStaleApply.console409Messages.length > 1) {
          errors.push(...expectedStaleApply.console409Messages.slice(1));
        }
        expectedStaleApply.console409Consumed = expectedStaleApply.console409Messages.length === 1;
        expectedStaleApply.active = false;
        await page.screenshot({ path: path.join(output, `production-notifications-edit-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await page.unroute(applyEndpoint);
        await editForm.locator('.production-routing-editor-actions a.btn-ghost').click();
        await page.waitForURL(url => url.pathname === '/bot/admin/projects' && url.searchParams.get('tab') === 'notifications' && !url.searchParams.has('edit_routing'));
        if (await page.locator('[data-current-routing-form]').count()) throw new Error('Cancel did not return to the read-only Notifications view');
        await record(page, '/bot/admin/projects?tab=notifications&edit_routing=1', locale.lang, viewport.name, 'pending WFA edit and stale Apply', 'forum rows and shared WFA detail stayed separate; staged User/Role additions and a reviewer-target removal remained local; 409 retained pending state; Cancel discarded edits');

        await gotoProduction(page, locale, 'notifications', '&edit_routing=1');
        const refreshForm = page.locator('[data-current-routing-form]');
        await refreshForm.locator('[data-routing-row][data-task-type="task-comp"] [data-select-task]').click();
        await refreshForm.locator('[data-wfa-add-target]').click();
        const refreshModal = page.locator('[data-wfa-add-modal]');
        await refreshModal.locator('[data-wfa-user-combobox]').click();
        await refreshModal.locator('[data-wfa-user-listbox] [data-wfa-option-value="22222222222222223"]').click();
        await refreshModal.locator('[data-wfa-add-confirm]').click();
        if (await refreshForm.locator('[data-apply-submit]').isDisabled()) throw new Error('staged reviewer target did not enable Apply before reload');
        await page.reload({ waitUntil: 'networkidle' });
        if (await page.locator('[data-current-routing-form] [data-apply-submit]').isEnabled()) throw new Error('Refresh persisted a browser-only pending reviewer change');
        if (!(await page.locator('[data-current-routing-form] [data-pending-status]').innerText()).includes(locale.lang === 'ja' ? '変更はありません' : 'No pending changes')) throw new Error('Refresh did not reset the pending reviewer state');

        await gotoProduction(page, locale, 'notifications', '&edit_routing=1');
        const applyForm = page.locator('[data-current-routing-form]');
        let appliedPayload = null;
        let appliedCount = 0;
        await page.route(applyEndpoint, async route => { appliedCount++; appliedPayload = route.request().postDataJSON(); await route.fulfill({ status: 200, contentType: 'application/json', body: '{"status":"applied"}' }); });
        await applyForm.locator('[data-routing-row][data-task-type="task-comp"] [data-select-task]').click();
        await applyForm.locator('[data-wfa-add-target]').click();
        await page.locator('[data-wfa-add-modal] [data-wfa-user-combobox]').click();
        await page.locator('[data-wfa-add-modal] [data-wfa-user-listbox] [data-wfa-option-value="22222222222222223"]').click();
        await page.locator('[data-wfa-add-modal] [data-wfa-add-confirm]').click();
        const appliedResponsePromise = page.waitForResponse(response => isNotificationsApplyRequest(response.request()));
        await applyForm.locator('[data-apply-submit]').click();
        const appliedResponse = await appliedResponsePromise;
        if (appliedResponse.status() !== 200 || appliedCount !== 1 || !appliedPayload?.expected_revision || appliedPayload.project_id !== 'reviewer-production' || appliedPayload.reviewer_changes?.length !== 1 || appliedPayload.reviewer_changes[0].task_type_id !== 'task-comp' || JSON.stringify(appliedPayload.reviewer_changes[0].add_user_ids) !== JSON.stringify(['22222222222222223'])) {
          throw new Error(`Apply did not submit exactly one reviewer-only delta with the current revision: status=${appliedResponse.status()} count=${appliedCount} payload=${JSON.stringify(appliedPayload)}`);
        }
        await page.waitForURL(url => url.pathname === '/bot/admin/projects' && url.searchParams.get('tab') === 'notifications' && !url.searchParams.has('edit_routing'));
        await page.unroute(applyEndpoint);
        await record(page, '/bot/admin/projects?tab=notifications&edit_routing=1', locale.lang, viewport.name, 'reviewer delta Apply', 'one reviewer-only Apply with the rendered revision redirected to the read-only view');

        await gotoProduction(page, locale, 'team');
        const teamTab = page.locator('#panel-team');
        if (await page.locator('.production-team-page').count() !== 1 || await page.locator('.production-wfa-recipients').count()) {
          throw new Error(`Team is not a separate read-only view in ${locale.lang}`);
        }
        if (await page.locator('form input[name="action"][value*="production_member"],form input[name="action"][value*="production_role"]').count()) throw new Error('Team exposed membership or role mutation');
        if ((await teamTab.innerText()).includes('Example task') || (await teamTab.innerText()).includes('Assigned')) throw new Error('Team inferred task assignments from Department membership');
        const teamText = await teamTab.innerText();
        for (const expected of locale.lang === 'ja' ? ['チーム', '役職', '要確認'] : ['Team', 'Position', 'Needs review']) {
          if (!teamText.includes(expected)) throw new Error(`Team view is missing ${expected} in ${locale.lang}`);
        }
        const teamHeaders = (await page.locator('.production-team-table thead th').allTextContents()).map(text => text.trim());
        const expectedTeamHeaders = locale.lang === 'ja'
          ? ['メンバー', 'Kitsuロール', '役職', 'Discord', '状態']
          : ['Member', 'Kitsu role', 'Position', 'Discord', 'Status'];
        if (JSON.stringify(teamHeaders) !== JSON.stringify(expectedTeamHeaders)) {
          throw new Error(`Team table does not match the five-column structure (no per-member action column) in ${locale.lang}: ${JSON.stringify(teamHeaders)}`);
        }
        // Linking lives only in the top-right User Linking page.
        if (await page.locator('.production-team-user-link,[data-open-team-link],[data-team-link-modal],.production-team-actions').count()) {
          throw new Error(`Team still has a per-member linking control in ${locale.lang}`);
        }
        const navLinking = await page.locator('nav a[href^="/bot/admin/users"]').count();
        if (navLinking < 1) throw new Error(`Top navigation has no User Linking entry in ${locale.lang}`);
        if (viewport.name === 'desktop') {
          // 761 / 880 / 1024: the Discord column keeps room for the @name, and nothing is clipped at the right edge.
          for (const width of [761, 880, 1024]) {
            await page.setViewportSize({ width, height: 900 });
            const band = await page.locator('.production-team-table').evaluate(table => {
              const wrap = table.closest('.production-team-table-wrap').getBoundingClientRect();
              const discord = table.querySelector('tbody .production-team-discord');
              const name = table.querySelector('tbody .production-team-discord-name');
              const cells = [...table.querySelectorAll('tbody tr:first-child > *')].map(cell => cell.getBoundingClientRect());
              return {
                tableRight: Math.round(table.getBoundingClientRect().right), wrapRight: Math.round(wrap.right),
                scroll: document.documentElement.scrollWidth - document.documentElement.clientWidth,
                discordWidth: Math.round(discord.getBoundingClientRect().width),
                nameVisible: name ? name.scrollWidth <= name.clientWidth + 1 : null,
                narrowest: Math.round(Math.min(...cells.map(rect => rect.width))), widths: cells.map(rect => Math.round(rect.width)), roleWraps: (() => { const role = table.querySelector('tbody tr:first-child > td:nth-child(2)'); if (!role) return false; const range = document.createRange(); range.selectNodeContents(role); return range.getClientRects().length > 1; })(),
              };
            });
            if (band.tableRight > band.wrapRight + 1 || band.scroll > 0 || band.discordWidth < 110 || band.nameVisible === false || band.narrowest < 60 || band.roleWraps) {
              throw new Error(`Team table is not readable at ${width}px in ${locale.lang}: ${JSON.stringify(band)}`);
            }
            await page.screenshot({ path: path.join(output, `production-team-${locale.lang}-${width}.png`), fullPage: true });
          }
          await page.setViewportSize({ width: viewport.width, height: viewport.height });
        }
        if (viewport.name === 'mobile') {
          const teamControls = await page.locator('.production-team-discord,.production-team-status').evaluateAll(cells => cells.flatMap(cell => {
            const cellRight = cell.getBoundingClientRect().right;
            return [...cell.querySelectorAll('.status-pill, button')].map(control => ({
              label: control.textContent.trim(),
              right: Math.round(control.getBoundingClientRect().right),
              cellRight: Math.round(cellRight),
            }));
          }));
          const overflow = teamControls.find(control => control.right > control.cellRight + 1);
          if (overflow) throw new Error(`Team status/action overflows its Discord cell at 390px in ${locale.lang}: ${JSON.stringify(overflow)}`);
        }
        const teamRows = await page.locator('.production-team-row').evaluateAll(rows => rows.map(row => {
          const style = getComputedStyle(row);
          const firstCell = row.querySelector('th,td');
          return { display: style.display, cells: row.children.length, borderTopStyle: style.borderTopStyle, firstCellBorderTopStyle: firstCell && getComputedStyle(firstCell).borderTopStyle, radius: style.borderRadius, background: style.backgroundColor, shadow: style.boxShadow };
        }));
        const expectedTeamDisplay = viewport.name === 'mobile' ? 'grid' : 'table-row';
        if (!teamRows.length || teamRows.some(row => row.display !== expectedTeamDisplay) || teamRows[0].firstCellBorderTopStyle !== 'none' || teamRows.slice(1).some(row => (viewport.name === 'mobile' ? row.borderTopStyle : row.firstCellBorderTopStyle) !== 'solid') || teamRows.some(row => row.radius !== '0px' || row.background !== 'rgba(0, 0, 0, 0)' || row.shadow !== 'none')) {
          throw new Error(`Production Team is not a compact responsive table in ${locale.lang}: ${JSON.stringify(teamRows)}`);
        }
        const teamColumnWidths = await page.locator('.production-team-table col').evaluateAll(nodes => nodes.map(node => getComputedStyle(node).width));
        if (teamColumnWidths.length !== 5 || (viewport.name === 'desktop' && teamColumnWidths.some(width => parseFloat(width) <= 0)) || (viewport.name === 'mobile' && teamRows.some(row => row.cells !== 5))) throw new Error(`Team lost stable five-column structure in ${locale.lang}/${viewport.name}: ${JSON.stringify({ teamColumnWidths, teamRows })}`);
        await page.screenshot({ path: path.join(output, `production-team-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await page.screenshot({ path: path.join(output, `production-rich-team-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?tab=team', locale.lang, viewport.name, 'live Production Team', 'Kitsu Team, effective role, derived Supervisor scope, and global User Linking state; no local membership editor');

        await gotoProduction(page, locale, 'settings');
        const settingsFocusChecked = await assertFocusRing(page, `Production settings in ${locale.lang}/${viewport.name}`);
        await record(page, '/bot/admin/projects?tab=settings', locale.lang, viewport.name, 'focus ring', `${settingsFocusChecked} controls show a computed outline and shadow on focus`);
        const configuredShellWidth = await page.locator('.production-context').evaluate(node => node.getBoundingClientRect().width);
        const settings = await page.locator('#panel-settings').innerText();
        const settingsPositions = [locale.lang === 'ja' ? 'ストレージ' : 'Storage', locale.lang === 'ja' ? '技術情報' : 'Technical details', locale.lang === 'ja' ? '診断' : 'Diagnostics', locale.lang === 'ja' ? '危険な操作' : 'Danger Zone'].map(label => settings.indexOf(label));
        if (settingsPositions.some(position => position < 0) || settingsPositions.some((position, index) => index > 0 && position <= settingsPositions[index - 1])) {
          throw new Error(`Settings sections are missing or out of order in ${locale.lang}: ${JSON.stringify(settingsPositions)}`);
        }
        const settingsLayout = await page.locator('.production-settings-list').evaluate(node => {
          const style = getComputedStyle(node);
          const sections = [...node.querySelectorAll(':scope > .production-settings-section')];
          return { display: style.display, columns: style.gridTemplateColumns.trim().split(/\s+/).length, gap: style.rowGap, sections: sections.length,
            surfaces: sections.map(section => { const computed = getComputedStyle(section); return { border: computed.borderTopStyle, width: computed.borderTopWidth, radius: computed.borderRadius, background: computed.backgroundColor, paddingTop: computed.paddingTop, paddingBottom: computed.paddingBottom }; }),
            summaryHeights: [...node.querySelectorAll(':scope > .production-settings-disclosure-row > summary')].map(summary => summary.getBoundingClientRect().height),
            disclosureRows: [...node.querySelectorAll(':scope > .production-settings-disclosure-row > summary')].map(summary => ({ marker: getComputedStyle(summary, '::before').content, height: summary.getBoundingClientRect().height })) };
        });
        // The visual acceptance requires a small visible gap between compact operational rows.
        // Four pixels is the shared spacing token; zero gap would collapse adjacent disclosures.
        if (settingsLayout.display !== 'grid' || settingsLayout.columns !== 1 || settingsLayout.gap !== '4px' || settingsLayout.sections !== 4 || settingsLayout.surfaces.some((section, index) => section.border !== (index === 0 ? 'none' : 'solid') || section.radius !== '0px' || section.background !== 'rgba(0, 0, 0, 0)' || parseFloat(index === 0 ? section.paddingBottom : section.paddingTop) > 14) || settingsLayout.summaryHeights.length !== 3 || settingsLayout.summaryHeights.some(value => value < 38 || value > 44) || settingsLayout.disclosureRows.some(row => row.marker === 'none' || row.marker === 'normal' || row.marker === '')) {
          throw new Error(`Settings are not a compact four-section vertical layout with clear disclosure indicators in ${locale.lang}: ${JSON.stringify(settingsLayout)}`);
        }
        if (await page.locator('#technical-details[open],#diagnostics[open],#danger-zone[open]').count()) throw new Error(`Settings disclosures must start collapsed in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `production-settings-collapsed-${locale.lang}-${viewport.name}.png`), fullPage: true });
        const saveButton = page.locator('.drive-storage-form [data-drive-save]');
        const storageInput = page.locator('#storage-url');
        const storageGeometry = await page.locator('.drive-storage-form').evaluate(form => {
          const input = form.querySelector('#storage-url').getBoundingClientRect();
          const button = form.querySelector('[data-drive-save]').getBoundingClientRect();
          const formRect = form.getBoundingClientRect();
          return { inputLeft: input.left, inputRight: input.right, inputTop: input.top, inputBottom: input.bottom, inputWidth: input.width,
            buttonLeft: button.left, buttonRight: button.right, buttonTop: button.top, buttonBottom: button.bottom, formWidth: formRect.width };
        });
        if (viewport.name === 'desktop' && (storageGeometry.inputWidth < storageGeometry.formWidth * .6 || storageGeometry.buttonLeft < storageGeometry.inputRight || Math.abs((storageGeometry.inputTop + storageGeometry.inputBottom) / 2 - (storageGeometry.buttonTop + storageGeometry.buttonBottom) / 2) > 3)) {
          throw new Error(`Storage input and Save do not share a full-width desktop row in ${locale.lang}: ${JSON.stringify(storageGeometry)}`);
        }
        if (viewport.name === 'mobile' && storageGeometry.buttonTop < storageGeometry.inputBottom) {
          throw new Error(`Storage Save should stack below the input on narrow mobile in ${locale.lang}: ${JSON.stringify(storageGeometry)}`);
        }
        const originalStorage = await storageInput.inputValue();
        if (!(await saveButton.isDisabled())) throw new Error(`Storage Save should start disabled in ${locale.lang}`);
        await storageInput.fill(`${originalStorage}/changed`);
        if (await saveButton.isDisabled()) throw new Error(`Storage Save did not enable after an actual edit in ${locale.lang}`);
        await storageInput.fill(originalStorage);
        if (!(await saveButton.isDisabled())) throw new Error(`Storage Save did not disable when the original value was restored in ${locale.lang}`);

        const technicalIndent = await page.locator('#technical-details').evaluate(node => ({
          summary: parseFloat(getComputedStyle(node.querySelector('summary')).paddingInlineStart),
          content: parseFloat(getComputedStyle(node.querySelector('.production-technical-details')).marginInlineStart),
        }));
        // Eight pixels is the shared compact inset; expanded key/value content must remain further in.
        if (technicalIndent.summary < 8 || technicalIndent.content < technicalIndent.summary) throw new Error(`Technical details indentation is not hierarchical: ${JSON.stringify(technicalIndent)}`);
        await page.locator('#technical-details summary').click();
        if (!(await page.locator('#technical-details[open]').count())) throw new Error(`Technical details did not expand in ${locale.lang}`);
        if (viewport.width <= 760) {
          const mobileTechnicalLayout = await page.locator('#technical-details .production-technical-details').evaluate(node => {
            const children = [...node.children];
            return {
              tracks: getComputedStyle(node).gridTemplateColumns.trim().split(/\s+/).filter(Boolean).length,
              leftEdges: [...new Set(children.map(child => Math.round(child.getBoundingClientRect().left)))],
              valueWidths: [...node.querySelectorAll('dd code')].map(code => code.getBoundingClientRect().width),
            };
          });
          if (mobileTechnicalLayout.tracks !== 1 || mobileTechnicalLayout.leftEdges.length !== 1 || mobileTechnicalLayout.valueWidths.length !== 3 || mobileTechnicalLayout.valueWidths.some(width => width <= 0)) {
            throw new Error(`Mobile Technical details must stack labels and give all copied identifiers usable width in ${locale.lang}: ${JSON.stringify(mobileTechnicalLayout)}`);
          }
        }
        const copyButtons = page.locator('#technical-details .production-copy-id');
        if (await copyButtons.count() !== 3) throw new Error(`Technical identifiers need three copy controls in ${locale.lang}`);
        const productionCopy = copyButtons.nth(0);
        const copyLabel = locale.lang === 'ja' ? 'コピーしました' : 'Copied';
        await productionCopy.click();
        const clipboardText = await page.evaluate(() => navigator.clipboard.readText());
        if (clipboardText !== 'reviewer-production' || (await productionCopy.innerText()) !== copyLabel) {
          throw new Error(`Production ID copy action failed in ${locale.lang}: button=${await productionCopy.innerText()}`);
        }
        await page.locator('#diagnostics > summary').click();
        if (!(await page.locator('#diagnostics[open]').count()) || await page.locator('#diagnostics details[open]').count()) throw new Error(`Diagnostics did not expand in a compact collapsed-details state in ${locale.lang}`);
        await page.locator('#danger-zone summary').click();
        if (!(await page.locator('#danger-zone[open]').count())) throw new Error(`Danger Zone did not expand in ${locale.lang}`);
        const dangerLabelColor = await page.locator('#danger-zone > summary').evaluate(node => {
          const probe = document.createElement('span');
          probe.style.color = 'var(--color-status-danger)';
          document.body.append(probe);
          const expected = getComputedStyle(probe).color;
          probe.remove();
          return { actual: getComputedStyle(node).color, expected };
        });
        if (dangerLabelColor.actual !== dangerLabelColor.expected) throw new Error(`Danger Zone disclosure label does not use the canonical semantic danger color in ${locale.lang}: ${JSON.stringify(dangerLabelColor)}`);
        await page.screenshot({ path: path.join(output, `production-settings-expanded-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await page.screenshot({ path: path.join(output, `production-settings-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await page.screenshot({ path: path.join(output, `production-rich-settings-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?tab=settings', locale.lang, viewport.name, 'settings and disclosures', `section order preserved; Save is change-sensitive; technical indentation=${JSON.stringify(technicalIndent)}`);

        await fixture(page, 'unconnected-production');
        await page.goto(`${base}/bot/admin/projects?project=reviewer-unconnected&lang=${locale.lang}`, { waitUntil: 'networkidle' });
        if (await page.locator('.production-context.production-unconfigured').count() !== 1 || await page.locator('.production-identity').count() !== 1 || await page.locator('.production-identity h1').innerText() !== 'Synthetic Unconnected Production' || await page.locator('.production-unconfigured-state').count() !== 1 || await page.locator('.production-tabs').count()) {
          throw new Error(`Unconfigured Production did not keep the shared shell without fabricated tabs/data in ${locale.lang}`);
        }
        const unconfiguredShellWidth = await page.locator('.production-context').evaluate(node => node.getBoundingClientRect().width);
        const unconfiguredOverflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
        const unconfiguredBackground = await page.evaluate(() => ({ color: getComputedStyle(document.body).backgroundColor, image: getComputedStyle(document.body).backgroundImage, symbol: document.querySelector('canvas[data-background="app-dots"]')?.dataset.gridSymbol }));
        const unconfiguredSurface = await page.locator('.production-unconfigured-state').evaluate(node => ({ background: getComputedStyle(node).backgroundColor, border: getComputedStyle(node).borderTopStyle, paddingInline: getComputedStyle(node).paddingInline, statusBackground: getComputedStyle(node.querySelector('[role="status"]')).backgroundColor }));
        if (configuredShellWidth !== unconfiguredShellWidth || unconfiguredOverflow || unconfiguredBackground.color !== 'rgb(7, 7, 7)' || unconfiguredBackground.image !== 'none' || unconfiguredBackground.symbol !== 'plus' || !(await page.locator('.production-unconfigured-state a[href*="/bot/setup"]').count()) || unconfiguredSurface.background !== 'rgba(0, 0, 0, 0)' || unconfiguredSurface.paddingInline !== '0px' || unconfiguredSurface.statusBackground === 'rgba(0, 0, 0, 0)') throw new Error(`Unconfigured Production must reuse the shared shell/background without a separate setup card in ${locale.lang}: ${JSON.stringify({ unconfiguredBackground, unconfiguredSurface })}`);
        await page.screenshot({ path: path.join(output, `production-unconfigured-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?project=reviewer-unconnected', locale.lang, viewport.name, 'unconfigured Production', 'shared identity/workbench shell with clear connect action and no fabricated configured-only data');
        await fixture(page, 'no-connected-production');
        await page.goto(`${base}/bot/admin/health?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        const unconnectedActions = await page.locator('.pipeline-health-action').evaluateAll(nodes => nodes.map(node => `${Math.round(node.getBoundingClientRect().width)}x${Math.round(node.getBoundingClientRect().height)}`));
        if (!unconnectedActions.length) throw new Error(`System Status unconnected state did not render a pipeline health action in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `system-status-unconnected-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/health', locale.lang, viewport.name, 'unconnected Production action', `pipeline actions ${unconnectedActions.join(', ')}`);
        await fixture(page, 'restore-connected-production');
        await fixture(page, 'ready');

        const legacyCases = [
          { query: 'storage-settings', panel: 'settings', target: '#storage', expanded: null },
          { query: 'activity', panel: 'overview', target: '#recent-activity', expanded: null },
          { query: 'troubleshooting', panel: 'settings', target: '#diagnostics', expanded: '#diagnostics' },
          { query: 'advanced', panel: 'settings', target: '#technical-details', expanded: '#technical-details' },
          { query: 'danger-zone', panel: 'settings', target: '#danger-zone', expanded: '#danger-zone' },
          { query: 'users', panel: 'team', target: '#production-team', expanded: null },
          { query: 'user-settings', panel: 'team', target: '#production-team', expanded: null },
          { query: 'reviewers', panel: 'notifications', target: '#wfa-recipients', expanded: null },
        ];
        for (const legacy of legacyCases) {
          await page.goto(`${base}/bot/admin/projects?project=reviewer-production&tab=${legacy.query}&lang=${locale.lang}`, { waitUntil: 'networkidle' });
          if (await page.locator(`#panel-${legacy.panel}`).count() !== 1 || await page.locator(legacy.target).count() !== 1) {
            throw new Error(`legacy Production destination ${legacy.query} did not map to ${legacy.panel}/${legacy.target}`);
          }
          if (legacy.expanded && !(await page.locator(legacy.expanded).evaluate(node => node.open))) throw new Error(`legacy Production disclosure ${legacy.query} did not open`);
          if (legacy.query !== 'users' && legacy.query !== 'user-settings') {
            const isFocused = await page.evaluate(selector => {
              const target = document.querySelector(selector);
              return !!target && (document.activeElement === target || target.querySelector('summary') === document.activeElement);
            }, legacy.target);
            if (!isFocused) throw new Error(`legacy Production destination ${legacy.query} did not receive focus`);
          }
          await record(page, `/bot/admin/projects?tab=${legacy.query}`, locale.lang, viewport.name, 'legacy route mapped', `mapped to ${legacy.panel}; destination ${legacy.target}`);
        }

        await page.goto(`${base}/bot/admin/health?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        const systemIndent = await page.locator('.pipeline-health-diagnostic').first().evaluate(node => ({
          summary: parseFloat(getComputedStyle(node.querySelector('summary')).paddingInlineStart),
          parent: parseFloat(getComputedStyle(node).marginInlineStart),
          content: parseFloat(getComputedStyle(node.querySelector('.pipeline-health-diagnostic-content')).marginInlineStart),
        }));
        if (systemIndent.parent < 12 || systemIndent.content < systemIndent.parent) throw new Error(`System Status disclosure indentation is not hierarchical: ${JSON.stringify(systemIndent)}`);
        await record(page, '/bot/admin/health', locale.lang, viewport.name, 'diagnostic disclosure indent', JSON.stringify(systemIndent));
      }
    }

    await gotoWFARecipients(page, locales[0]);
    if (await page.locator('#tab-reviewers').count() || await page.locator('.production-tabs [role="tab"]').filter({ hasText: /^Reviewers$/ }).count()) throw new Error('Reviewers remains a primary Production tab');
    await assertAutomatic(page, locales[0], compositingAutomatic, [
      '@Departmentless Global', '@Wrong Department Global', '@Manager Global', '@Admin Global',
      '@Demoted Global', '@Project Manager Global', '@position-only', '@inactive', '@kitsu-bot',
    ]);
    const productionIdentity = await page.locator('.production-identity').innerText();
    if (!productionIdentity.includes('Synthetic Review Production')) throw new Error('Production identity header is missing the selected Production name');
    await gotoProduction(page, locales[0], 'team');
    const teamText = await page.locator('#production-team').innerText();
    for (const expected of ['Global Admin', 'Guild Nick Supervisor', 'Global Name Fallback', '@username-fallback']) {
      if (!teamText.includes(expected)) throw new Error(`Production Team view is missing ${expected}`);
    }
    for (const stale of ['Automatic inactive while overridden', 'Add Production member', 'Remove Production member', 'Reviewer / Checker task types', 'Production Manager fallback', 'global CheckerMap']) {
      if (teamText.includes(stale)) throw new Error(`stale/manual Reviewer copy remains: ${stale}`);
    }

    const states = [
      { name: 'empty-team', expected: 'The Kitsu Production Team is empty', team: true },
      { name: 'team-failure', expected: 'Could not load the Kitsu Production Team', team: true },
      { name: 'no-matching', expected: 'No Supervisor' },
      { name: 'no-linked', expected: 'No Supervisor' },
      { name: 'discord-failure', expected: 'Unavailable' },
      { name: 'stale-membership', expected: 'No Supervisor' },
    ];
    for (const state of states) {
      await fixture(page, state.name);
      if (state.team) {
        await gotoProduction(page, locales[0], 'team');
        if (!(await page.locator('main').innerText()).includes(state.expected)) throw new Error(`${state.name} Team state is unclear`);
      } else {
        await gotoWFARecipients(page, locales[0], '&edit_routing=1');
        const editForm = page.locator('[data-current-routing-form]');
        const matchingRoute = editForm.locator('[data-routing-row][data-task-type="task-comp"]');
        await matchingRoute.locator('[data-select-task]').click();
        const automatic = editForm.locator('[data-wfa-automatic]');
        if (!(await automatic.isVisible())) throw new Error(`${state.name} WFA detail did not open for the selected Task Type`);
        const automaticText = await automatic.innerText();
        if (!automaticText.toLowerCase().includes(state.expected.toLowerCase())) throw new Error(`${state.name} Automatic state is unclear in the read-only editor summary: ${automaticText}`);
        await gotoWFARecipients(page, locales[0]);
        const effectiveRow = page.locator('.production-notification-table tbody tr[data-task-type-id="task-comp"]');
        const effectiveText = await effectiveRow.innerText();
        if (await effectiveRow.locator('[data-wfa-group],.production-wfa-kind').count()) throw new Error(`${state.name} read mode exposes Automatic/Additional provenance`);
        if (state.name === 'no-matching' && (!effectiveText.includes('@Artist Global') || !effectiveText.includes('@Reviewers'))) throw new Error(`no-matching read mode does not show the remaining effective overrides: ${effectiveText}`);
      }
      await record(page, state.team ? '/bot/admin/projects?tab=team' : '/bot/admin/projects?tab=notifications', 'en', 'desktop', state.name, `visible fail-closed state: ${state.expected}`);
    }
    await fixture(page, 'no-roles');
    await gotoWFARecipients(page, locales[0], '&edit_routing=1');
    const emptyRoleEditForm = page.locator('[data-current-routing-form]');
    await emptyRoleEditForm.locator('[data-routing-row][data-task-type="task-comp"] [data-select-task]').click();
    await emptyRoleEditForm.locator('[data-wfa-add-target]').click();
    const emptyRoleModal = page.locator('[data-wfa-add-modal]');
    await emptyRoleModal.locator('#wfa-role-tab').click();
    if (!(await emptyRoleModal.innerText()).includes('No custom Discord roles are configured.')) throw new Error('A genuine empty role response is not distinguished from an unavailable role lookup');
    if (await emptyRoleModal.locator('[data-wfa-role-id] option[value="33333333333333331"]').count()) throw new Error('no-roles scenario left a Role target available');
    if (await emptyRoleModal.locator('[data-wfa-role-combobox]:visible').count()) throw new Error('No-role state must explain the empty list without showing a blank picker');
    if (!(await emptyRoleModal.locator('[data-wfa-add-confirm]').isDisabled())) throw new Error('Role Add must be disabled when the Guild has no custom roles');
    await page.screenshot({ path: path.join(output, 'production-notifications-add-recipient-roles-empty-en-desktop.png'), fullPage: true });
    await emptyRoleModal.locator('[data-wfa-add-cancel]').click();

    await fixture(page, 'non-mentionable-roles');
    await gotoWFARecipients(page, locales[0], '&edit_routing=1');
    const nonMentionableForm = page.locator('[data-current-routing-form]');
    await nonMentionableForm.locator('[data-routing-row][data-task-type="task-comp"] [data-select-task]').click();
    await nonMentionableForm.locator('[data-wfa-add-target]').click();
    const nonMentionableModal = page.locator('[data-wfa-add-modal]');
    await nonMentionableModal.locator('#wfa-role-tab').click();
    if (!(await nonMentionableModal.innerText()).includes('No roles are eligible for a verified destination.')) throw new Error('Non-mentionable Guild roles are not explained distinctly');
    const nonMentionableCombo = nonMentionableModal.locator('[data-wfa-role-combobox]');
    if (!(await nonMentionableCombo.isVisible())) throw new Error('Existing non-mentionable Guild roles must remain visible with a reason');
    await nonMentionableCombo.click();
    const disabledRole = nonMentionableModal.locator('[data-wfa-role-listbox] [role="option"][data-wfa-option-value="33333333333333332"]');
    if (!(await disabledRole.isVisible()) || await disabledRole.getAttribute('aria-disabled') !== 'true' || !(await disabledRole.innerText()).includes('Not mentionable')) throw new Error('Non-mentionable role is not visibly disabled with its reason');
    if (await nonMentionableModal.locator('[data-wfa-role-listbox] [data-wfa-option-value="11111111111111111"]').count()) throw new Error('@everyone must never appear in the custom role picker');
    await disabledRole.click({ force: true });
    if (await nonMentionableModal.locator('[data-wfa-role-id]').inputValue() || !(await nonMentionableModal.locator('[data-wfa-add-confirm]').isDisabled())) throw new Error('Non-mentionable role selection must not create an eligible target');
    await page.screenshot({ path: path.join(output, 'production-notifications-add-recipient-roles-non-mentionable-en-desktop.png'), fullPage: true });
    await nonMentionableModal.locator('[data-wfa-add-cancel]').click();

    await fixture(page, 'bot-can-mention-roles');
    await gotoWFARecipients(page, locales[0], '&edit_routing=1');
    const permittedRoleForm = page.locator('[data-current-routing-form]');
    await permittedRoleForm.locator('[data-routing-row][data-task-type="task-comp"] [data-select-task]').click();
    await permittedRoleForm.locator('[data-wfa-add-target]').click();
    const permittedRoleModal = page.locator('[data-wfa-add-modal]');
    await permittedRoleModal.locator('#wfa-role-tab').click();
    await permittedRoleModal.locator('[data-wfa-role-combobox]').click();
    const permittedRoleOption = permittedRoleModal.locator('[data-wfa-role-listbox] [role="option"][data-wfa-option-value="33333333333333332"]');
    if (await permittedRoleOption.getAttribute('aria-disabled') !== 'true' || !(await permittedRoleOption.innerText()).includes('Not mentionable')) throw new Error('Role send access is verified on apply only, so a non-mentionable Role must stay disabled even when the Bot could mention roles');
    await permittedRoleOption.click({ force: true });
    if (await permittedRoleModal.locator('[data-wfa-role-id]').inputValue() !== '') throw new Error('the non-mentionable Role must stay unselectable until it is applied');
    await page.screenshot({ path: path.join(output, 'production-notifications-add-recipient-roles-bot-can-mention-en-desktop.png'), fullPage: true });
    await gotoWFARecipients(page, locales[0], '&edit_routing=1');

    for (const failure of [
      { scenario: 'roles-forbidden', status: 'HTTP 403', file: 'production-notifications-add-recipient-roles-forbidden-en-desktop.png' },
      { scenario: 'roles-rate-limited', status: 'HTTP 429', file: 'production-notifications-add-recipient-roles-rate-limited-en-desktop.png' },
    ]) {
      await fixture(page, failure.scenario);
      await gotoWFARecipients(page, locales[0], '&edit_routing=1');
      const failureForm = page.locator('[data-current-routing-form]');
      await failureForm.locator('[data-routing-row][data-task-type="task-comp"] [data-select-task]').click();
      await failureForm.locator('[data-wfa-add-target]').click();
      const failureModal = page.locator('[data-wfa-add-modal]');
      await failureModal.locator('#wfa-role-tab').click();
      // Display no longer calls Discord per render, so a failing role lookup
      // shows as not-yet-available instead of a per-request HTTP status.
      if (await failureModal.locator('[data-wfa-role-combobox]:visible').count()) throw new Error(`${failure.scenario} must not present an unavailable role list as selectable`);
      if (!(await failureModal.locator('[data-wfa-add-confirm]').isDisabled())) throw new Error(`${failure.scenario} must fail closed with Add disabled`);
      await page.screenshot({ path: path.join(output, failure.file), fullPage: true });
      await gotoWFARecipients(page, locales[0], '&edit_routing=1');
    }
    await fixture(page, 'ready');

    // Guild channel list cache acceptance: cold and stale caches under a
    // A long Retry-After on the member and role reads must never reach the
    // display paths: each screen has to paint from the cached directory (or
    // the not-yet-loaded note) well inside the retry window.
    await fixture(page, 'directory-stale-rate-limited');
    for (const screen of [
      { tab: 'team', extra: '', file: 'production-team-directory-rate-limited-en-desktop.png' },
      { tab: 'notifications', extra: '', file: 'production-notifications-directory-rate-limited-en-desktop.png' },
      { tab: 'notifications', extra: '&edit_routing=1', file: 'production-routing-directory-rate-limited-en-desktop.png' },
    ]) {
      const startedAt = Date.now();
      await page.goto(`${base}/bot/admin/projects?project=reviewer-production&tab=${screen.tab}&lang=en${screen.extra}`, { waitUntil: 'domcontentloaded', timeout: 15000 });
      const screenBody = await page.locator('main').innerText();
      const elapsed = Date.now() - startedAt;
      if (elapsed >= 2000) throw new Error(`the ${screen.tab}${screen.extra} screen blocked on a rate-limited Discord directory read: ${elapsed}ms`);
      if (!screenBody.includes('Discord server membership is loading in the background') && !screenBody.includes('Discord is rate limiting the requests, so the member and role information shown is slightly old.')) {
        throw new Error(`the ${screen.tab}${screen.extra} screen under a rate-limited directory read did not explain the unverified directory: ${JSON.stringify(screenBody.slice(0, 400))}`);
      }
      await page.screenshot({ path: path.join(output, screen.file), fullPage: true });
      await record(page, `/bot/admin/projects?tab=${screen.tab}${screen.extra}`, 'en', 'desktop', 'rate-limited Discord directory', `rendered in ${elapsed}ms from the cached or not-yet-loaded directory without waiting on the rate limit`);
      if (screen.tab === 'notifications') {
        // The page-level badge must never claim a healthy directory while the
        // member or role snapshot is stale or unrefreshable.
        const badge = (await page.locator('.production-notification-actions .status-pill, .production-routing-editor > .page-heading .status-pill').first().innerText()).trim();
        if (badge !== 'Needs review') throw new Error(`the notification badge claims "${badge}" from an unrefreshable Discord directory (${screen.extra}); expected Needs review`);
      }
    }
    await fixture(page, 'directory-warm');
    await page.goto(`${base}/bot/admin/projects?project=reviewer-production&tab=notifications&lang=en`, { waitUntil: 'networkidle' });
    const warmBadge = (await page.locator('.production-notification-actions .status-pill, .production-routing-editor > .page-heading .status-pill').first().innerText()).trim();
    if (warmBadge !== 'Healthy') throw new Error(`the notification badge reads "${warmBadge}" after the Discord directory refreshed successfully`);

    // rate-limited Discord channel list must keep the pages open, with
    // cached-only rendering and the manual refetch action visible.
    await page.setViewportSize({ width: 1440, height: 1000 });
    await fixture(page, 'channels-rate-limited');
    await page.goto(`${base}/bot/admin/forum?project=reviewer-production&lang=en`, { waitUntil: 'networkidle' });
    const coldForumBody = await page.locator('main').innerText();
    if (!coldForumBody.includes('Could not read the Discord forum list')) throw new Error('forum settings with a cold cache under a channel rate limit must open with the read-failure note');
    const coldRefetchLink = page.locator('a[href*="/bot/admin/refresh-discord-channels"]');
    if (!(await coldRefetchLink.count()) || !(await coldRefetchLink.first().isVisible())) throw new Error('forum settings under a channel rate limit must offer the manual refetch action');
    await coldRefetchLink.first().click();
    await page.waitForURL(url => url.pathname === '/bot/admin/forum', { timeout: 10000 });
    await page.waitForLoadState('networkidle');
    if (!(await page.locator('main').innerText()).includes('Could not read the Discord forum list')) throw new Error('post-refetch forum render lost the read-failure note');
    await page.screenshot({ path: path.join(output, 'forum-channels-rate-limited-cold-en-desktop.png'), fullPage: true });
    await record(page, '/bot/admin/forum?project=reviewer-production', 'en', 'desktop', 'forum settings cold under channel rate limit', 'the page opened without blocking, the channel read failure stayed confined to its note, and the manual refetch action returned safely to the page');

    await fixture(page, 'channels-stale-rate-limited');
    await page.goto(`${base}/bot/admin/forum?project=reviewer-production&lang=en`, { waitUntil: 'networkidle' });
    const staleForumSelect = page.locator('form.section-stack select[name="tt_forum"]');
    if (!(await staleForumSelect.locator('option[value="66666666666666661"]').count())) throw new Error('forum settings with a stale cache must keep rendering the cached forum options');
    const staleForumBody = await page.locator('main').innerText();
    if (!staleForumBody.includes('Discord is rate limiting the requests, so the channel information shown is slightly old.')) throw new Error('forum settings stale render must explain the rate-limited fallback');
    if (!(await page.locator('a[href*="/bot/admin/refresh-discord-channels"]').count())) throw new Error('forum settings stale render must offer the manual refetch action');
    await page.screenshot({ path: path.join(output, 'forum-channels-rate-limited-stale-en-desktop.png'), fullPage: true });
    await record(page, '/bot/admin/forum?project=reviewer-production', 'en', 'desktop', 'forum settings stale under channel rate limit', 'cached forum options stayed visible with the rate-limit notice and the refetch action');

    await page.goto(`${base}/bot/admin/forum?project=reviewer-production&lang=ja`, { waitUntil: 'networkidle' });
    const staleForumBodyJa = await page.locator('main').innerText();
    if (!staleForumBodyJa.includes('Discordの制限中のため、少し古いチャンネル情報を表示しています。') || !staleForumBodyJa.includes('チャンネル情報を再取得')) throw new Error(`ja stale notice missing from forum settings: ${JSON.stringify(staleForumBodyJa.slice(0, 300))}`);
    await record(page, '/bot/admin/forum?project=reviewer-production', 'ja', 'desktop', 'forum settings stale ja notice', 'ja render kept the cached options and the チャンネル情報を再取得 action');

    await fixture(page, 'channels-unconnected');
    await page.goto(`${base}/bot/setup?wizard_step=5&project=reviewer-unconnected&plan_guild=${guildID}&lang=en`, { waitUntil: 'networkidle' });
    const wizardPlanBody = await page.locator('body').innerText();
    if (!wizardPlanBody.includes('The server channels could not be read. No changes were made.')) throw new Error('wizard plan with a cold cache under a channel rate limit must open with the unavailable note');
    if (!(await page.locator('a[href*="/bot/admin/refresh-discord-channels"]').count())) throw new Error('wizard plan under a channel rate limit must offer the manual refetch action');
    await page.screenshot({ path: path.join(output, 'wizard-channels-rate-limited-en-desktop.png'), fullPage: true });
    await record(page, '/bot/setup?wizard_step=5', 'en', 'desktop', 'wizard plan cold under channel rate limit', 'the plan step opened with the unavailable note and the refetch action');
    await fixture(page, 'channels-warm');

    // JP/EN and desktop/mobile acceptance for Production Users, User Linking, and System Status.
    for (const locale of locales) {
      for (const viewport of viewports) {
        await page.setViewportSize({ width: viewport.width, height: viewport.height });

        await page.goto(`${base}/bot/admin?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        if (!(await page.locator('main').innerText()).trim()) throw new Error(`Dashboard did not render in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `dashboard-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin', locale.lang, viewport.name, 'ready', 'Dashboard rendered without overflow or mojibake');

        await page.goto(`${base}/bot/admin/bot?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        if (!(await page.locator('.connections-summary-grid').count())) throw new Error(`Connections did not render in ${locale.lang}/${viewport.name}`);
        await page.screenshot({ path: path.join(output, `connections-read-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/bot', locale.lang, viewport.name, 'read only', 'Kitsu and Discord connection summaries rendered');

        await page.goto(`${base}/bot/admin/bot?edit=1&lang=${locale.lang}`, { waitUntil: 'networkidle' });
        if (!(await page.locator('.connection-external-url-controls').count()) || !(await page.locator('#save-external-kitsu-url').count())) throw new Error(`Connections edit controls did not render in ${locale.lang}/${viewport.name}`);
        await page.screenshot({ path: path.join(output, `connections-edit-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/bot?edit=1', locale.lang, viewport.name, 'edit view, no submission', 'connection controls rendered without mutating settings');

        if (viewport.name === 'desktop') {
          for (const backgroundViewport of backgroundViewports) {
            await page.setViewportSize({ width: backgroundViewport.width, height: backgroundViewport.height });
            await page.goto(`${base}/bot/admin?lang=${locale.lang}`, { waitUntil: 'networkidle' });
            await assertBackgroundCanvas(page, 'app-dots', locale, backgroundViewport, `app-background-${locale.lang}-${backgroundViewport.name}.png`);
          }
          await page.setViewportSize({ width: viewport.width, height: viewport.height });
          await page.goto(`${base}/bot/admin?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        }

        await gotoWFARecipients(page, locale);
        if (!(await page.locator('.production-notification-table').count())) throw new Error(`Notifications table missing in ${locale.lang}`);
        await assertAutomatic(page, locale, compositingAutomatic);
        if (await page.locator('#tab-reviewers').count()) throw new Error(`Reviewers is still a primary tab in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `wfa-recipients-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?tab=notifications', locale.lang, viewport.name, 'ready', 'WFA Automatic and additional recipients rendered without overflow or mojibake');

        await gotoProduction(page, locale, 'team');
        if (!(await page.locator('#production-team').count())) throw new Error(`Production Team view missing in ${locale.lang}`);
        if (await page.locator('form input[name="action"][value*="production_member"],form input[name="action"][value*="production_role"]').count()) throw new Error(`Team mutation controls appeared in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `production-team-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?tab=team', locale.lang, viewport.name, 'ready', 'read-only live Team view and derived Supervisor scope rendered without overflow or mojibake');

        await page.goto(`${base}/bot/admin/users?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        if (!(await page.locator('#global-discord-guild').count())) throw new Error(`User Linking server selector missing in ${locale.lang}`);
        if (await page.locator('.user-linking-table').count()) throw new Error(`User Linking table appeared before explicit server selection in ${locale.lang}`);
        if ((await page.locator('.user-linking-select-hint').innerText()).trim() !== (locale.lang === 'ja' ? 'Discordサーバーを選択してください。' : 'Select a Discord server first.')) throw new Error(`User Linking selection prompt is not concise in ${locale.lang}`);
        if (await page.locator('.user-linking-server-select').evaluate(node => getComputedStyle(node).borderBottomWidth !== '0px')) throw new Error(`unselected User Linking has a bottom divider in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `user-linking-${locale.lang}-${viewport.name}-unselected.png`), fullPage: true });
        await record(page, '/bot/admin/users', locale.lang, viewport.name, 'server unselected', 'compact server selector rendered without an unselected-state mapping table');

        await page.goto(`${base}/bot/admin/users?lang=${locale.lang}&discord_guild_id=${guildID}`, { waitUntil: 'networkidle' });
        if (!(await page.locator('.user-linking-table').count())) throw new Error(`User Linking table missing in ${locale.lang}`);
        const selectedContext = await page.locator('.user-linking-directory').innerText();
        if (/Showing Discord server|表示中のDiscordサーバー/.test(selectedContext)) throw new Error(`User Linking repeats the selected server context in ${locale.lang}`);
        if (await page.locator('.user-linking-directory').evaluate(node => getComputedStyle(node).borderBottomWidth !== '0px')) throw new Error(`selected User Linking selector adds a duplicate divider in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `user-linking-${locale.lang}-${viewport.name}-selected.png`), fullPage: true });
        await record(page, '/bot/admin/users', locale.lang, viewport.name, 'ready', 'four-column User Linking table rendered');

        const nameSyncToggle = page.locator('.user-linking-name-sync');
        if (await nameSyncToggle.count() !== 1) throw new Error(`Display name sync toggle card missing in ${locale.lang}/${viewport.name}`);
        const syncTitle = locale.lang === 'ja' ? 'Discord表示名の自動同期' : 'Automatic Discord display name sync';
        if ((await nameSyncToggle.locator('h2').innerText()).trim() !== syncTitle) throw new Error(`Display name sync title is not localized in ${locale.lang}`);
        const syncToggleBox = nameSyncToggle.locator('input[name="display_name_sync_enabled"]');
        if (await syncToggleBox.count() !== 1 || !(await syncToggleBox.isChecked())) throw new Error(`Display name sync must default to ON in ${locale.lang}`);
        const syncMembersCard = page.locator('.user-linking-name-sync-members');
        if (await syncMembersCard.count() !== 1) throw new Error(`Per-member name sync card missing in ${locale.lang}/${viewport.name}`);
        const membersTitle = locale.lang === 'ja' ? 'メンバーごとの自動同期設定' : 'Per-member sync settings';
        if ((await syncMembersCard.locator('h2').innerText()).trim() !== membersTitle) throw new Error(`Per-member name sync title is not localized in ${locale.lang}`);
        const memberRows = await syncMembersCard.locator('.name-sync-member').count();
        const memberOptOuts = await syncMembersCard.locator('input[name^="sync_member_excluded."]').count();
        if (!memberRows || memberOptOuts !== memberRows) throw new Error(`Per-member opt-out checkboxes missing in ${locale.lang}: rows=${memberRows} boxes=${memberOptOuts}`);
        if (await syncMembersCard.locator('button[name="restore_kitsu_id"]').count()) throw new Error(`Restore action appeared without a recorded original name in ${locale.lang}`);
        if (await syncMembersCard.locator('input[name="sync_member_kitsu_id"]').count() !== memberRows) throw new Error(`Per-member opt-out rows without a Kitsu identity in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `user-linking-${locale.lang}-${viewport.name}-name-sync.png`), fullPage: true });
        await record(page, '/bot/admin/users', locale.lang, viewport.name, 'name sync', 'global toggle defaulted ON with one opt-out per linked member and no restore before an original name is recorded');

        await fixture(page, 'user-linking-long-label');
        await page.goto(`${base}/bot/admin/users?lang=${locale.lang}&discord_guild_id=${guildID}`, { waitUntil: 'networkidle' });
        const longLabelLayout = await page.evaluate(() => {
          const actions = [...document.querySelectorAll('.user-link-actions')].find((node) => {
            const select = node.querySelector('select');
            return select && [...select.selectedOptions].some((option) => (option.textContent || '').includes('佐々木さんとピーちゃん'));
          });
          if (!actions) return null;
          const select = actions.querySelector('select');
          const row = actions.closest('tr');
          const button = row ? row.querySelector('button[name="unlink_user_id"]') : null;
          const selectBox = select.getBoundingClientRect();
          const buttonBox = button ? button.getBoundingClientRect() : null;
          const midDiff = buttonBox ? Math.abs((selectBox.top + selectBox.height / 2) - (buttonBox.top + buttonBox.height / 2)) : null;
          return {
            selectWidth: Math.round(selectBox.width),
            buttonWidth: buttonBox ? Math.round(buttonBox.width) : null,
            midDiff: midDiff === null ? null : Math.round(midDiff * 10) / 10,
            buttonBelow: buttonBox ? buttonBox.top >= selectBox.bottom - 2 : null,
            overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          };
        });
        if (!longLabelLayout) throw new Error(`long Discord nickname row missing in ${locale.lang}/${viewport.name}`);
        if (longLabelLayout.overflow > 1) throw new Error(`long-label actions overflow ${longLabelLayout.overflow}px in ${locale.lang}/${viewport.name}`);
        if (viewport.name === 'desktop') {
          if (longLabelLayout.buttonBelow) throw new Error(`Unlink button dropped below the select with a long label on desktop in ${locale.lang}: ${JSON.stringify(longLabelLayout)}`);
          if (longLabelLayout.midDiff > 3) throw new Error(`long-label select and Unlink button not on one line on desktop in ${locale.lang}: ${JSON.stringify(longLabelLayout)}`);
        } else if (!longLabelLayout.buttonBelow) {
          throw new Error(`long-label mobile stacking regressed in ${locale.lang}: ${JSON.stringify(longLabelLayout)}`);
        }
        await page.screenshot({ path: path.join(output, `user-linking-${locale.lang}-${viewport.name}-long-label.png`), fullPage: true });
        await record(page, '/bot/admin/users', locale.lang, viewport.name, 'long label', viewport.name === 'desktop' ? 'long Discord nickname ellipsized inside the select beside the Unlink button' : 'long Discord nickname keeps mobile stacking without horizontal overflow');
        await fixture(page, 'ready');

        await fixture(page, 'name-sync-original');
        await page.goto(`${base}/bot/admin/users?lang=${locale.lang}&discord_guild_id=${guildID}`, { waitUntil: 'networkidle' });
        const restoreCard = page.locator('.user-linking-name-sync-members');
        const restoreButtons = restoreCard.locator('button[name="restore_kitsu_id"]');
        if (await restoreButtons.count() !== 1) throw new Error(`Restore action must appear once for the one recorded original name in ${locale.lang}/${viewport.name}: ${await restoreButtons.count()}`);
        if ((await restoreButtons.getAttribute('value')) !== 'person-artist') throw new Error(`Restore action targets the wrong member in ${locale.lang}`);
        const originalHint = (await restoreCard.locator('.name-sync-original').innerText()).trim();
        const originalPrefix = locale.lang === 'ja' ? '元の名前: ' : 'Original name: ';
        if (!originalHint.startsWith(originalPrefix) || !originalHint.includes('Synthetic Artist')) throw new Error(`Recorded original name is not shown in ${locale.lang}: ${JSON.stringify(originalHint)}`);
        const excludedBox = restoreCard.locator('input[name="sync_member_excluded.person-global-admin"]');
        if (await excludedBox.count() !== 1 || !(await excludedBox.isChecked())) throw new Error(`An excluded member is not rendered as checked in ${locale.lang}`);
        const keptBox = restoreCard.locator('input[name="sync_member_excluded.person-artist"]');
        if (await keptBox.count() !== 1 || await keptBox.isChecked()) throw new Error(`A synced member must stay unchecked in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `user-linking-${locale.lang}-${viewport.name}-name-sync-original.png`), fullPage: true });
        await record(page, '/bot/admin/users', locale.lang, viewport.name, 'name sync original', 'restore action appeared only for the member with a recorded original name, beside the checked opt-out');

        await page.goto(`${base}/bot/admin/users?lang=${locale.lang}&discord_guild_id=${guildID}&msg=display_name_restore_missing`, { waitUntil: 'networkidle' });
        const missingNotice = page.locator('main .notice-error');
        if (await missingNotice.count() !== 1) throw new Error(`Restore without a recorded original did not surface a failure notice in ${locale.lang}`);
        const missingText = locale.lang === 'ja' ? 'このメンバーの元の名前は記録されていません' : 'No original name is recorded for this member';
        if (!(await missingNotice.innerText()).includes(missingText)) throw new Error(`Restore failure notice is not localized in ${locale.lang}: ${JSON.stringify(await missingNotice.innerText())}`);
        await record(page, '/bot/admin/users', locale.lang, viewport.name, 'restore without record', 'the missing-original restore result surfaced as a localized failure notice');

        await fixture(page, 'name-sync-clear');
        await page.goto(`${base}/bot/admin/users?lang=${locale.lang}&discord_guild_id=${guildID}`, { waitUntil: 'networkidle' });
        if (await page.locator('button[name="restore_kitsu_id"]').count()) throw new Error(`Restore action survived after the original record was cleared in ${locale.lang}`);
        const clearedBox = page.locator('input[name="sync_member_excluded.person-global-admin"]');
        if (await clearedBox.count() !== 1 || await clearedBox.isChecked()) throw new Error(`Cleared exclusion stayed checked in ${locale.lang}`);
        await record(page, '/bot/admin/users', locale.lang, viewport.name, 'name sync cleared', 'clearing the original record removed the restore action and the cleared opt-out');
        await fixture(page, 'ready');

        await fixture(page, 'discord-failure');
        await page.goto(`${base}/bot/admin/users?lang=${locale.lang}&discord_guild_id=${guildID}`, { waitUntil: 'networkidle' });
        const lookupFailure = page.locator('.user-linking-lookup-error');
        if (await lookupFailure.count() !== 1 || await page.locator('.user-linking-table').count()) throw new Error(`Discord lookup failure was not distinguished from an empty User Linking list in ${locale.lang}`);
        const botActions = lookupFailure.locator('a[href^="/bot/admin/bot?lang="]');
        if (await botActions.count() !== 1 || await lookupFailure.locator('details[open]').count() || await lookupFailure.locator('a[href*="/bot/admin/projects"]').count()) throw new Error(`Discord lookup failure must show one Bot connection action and collapsed details in ${locale.lang}`);
        if ((await lookupFailure.innerText()).includes(locale.lang === 'ja' ? '選択できるDiscordユーザーがありません' : 'No Discord users are available')) throw new Error(`Discord lookup failure was rendered as a successful empty list in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `user-linking-${locale.lang}-${viewport.name}-discord-error.png`), fullPage: true });
        await record(page, '/bot/admin/users', locale.lang, viewport.name, 'Discord lookup failure', 'compact localized failure with one Bot connection action and collapsed diagnostics');
        await fixture(page, 'ready');

        await page.goto(`${base}/bot/admin/health?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        if (!(await page.locator('main').innerText()).trim()) throw new Error(`System Status did not render in ${locale.lang}`);
        const graphContract = await page.evaluate(() => ({
          lines: document.querySelectorAll('.telemetry-line').length,
          bars: document.querySelectorAll('.telemetry-bar').length,
          failureMarks: document.querySelectorAll('.telemetry-failure').length,
          oldDetails: document.querySelectorAll('.pipeline-health-details,[data-open-pipeline-details]').length,
          redundantResponseLabels: [...document.querySelectorAll('.api-observation-label')].filter(node => /Current response time|現在の応答時間/.test(node.textContent || '')).length,
          plots: [...document.querySelectorAll('.api-sparkline')].map(svg => ({
            baselineLeft: Number(svg.querySelector('.chart-baseline')?.getAttribute('x1')),
            baselineRight: Number(svg.querySelector('.chart-baseline')?.getAttribute('x2')),
            labels: [...svg.querySelectorAll('.chart-time-label')].map(node => [Number(node.getAttribute('x')), node.textContent.trim()]),
            points: [...svg.querySelectorAll('.telemetry-point.success')].map(node => Number(node.getAttribute('cx'))),
            paths: [...svg.querySelectorAll('.telemetry-line')].map(node => node.getAttribute('d')),
          })),
          selector: document.querySelector('[data-system-status-window]') !== null,
          generatedAt: document.querySelector('[data-system-status-refresh]')?.textContent.includes('payload.generated_at') || false,
        }));
        const observabilityHeadingInset = await page.locator('.system-status-sections > .system-observability').evaluate(section => {
          const heading = section.querySelector(':scope > .page-heading h2');
          return heading ? heading.getBoundingClientRect().top - section.getBoundingClientRect().top : -1;
        });
        if (observabilityHeadingInset < 12) throw new Error(`API response heading is too close to its section boundary in ${locale.lang}/${viewport.name}: ${observabilityHeadingInset}px`);
        const expectedLabels = locale.lang === 'ja' ? ['60秒', '30秒', '今'] : ['60s', '30s', 'Now'];
        const expectedX = [44, 248, 452];
        if (graphContract.lines !== 2 || graphContract.bars || graphContract.failureMarks || graphContract.oldDetails || graphContract.redundantResponseLabels || graphContract.selector || !graphContract.generatedAt || graphContract.plots.length !== 2 || graphContract.plots.some(plot => plot.baselineLeft !== 44 || plot.baselineRight !== 452 || plot.labels.some((label, index) => label[0] !== expectedX[index] || label[1] !== expectedLabels[index]) || plot.points.some(x => x < 48 || x > 448) || plot.paths.length !== 1 || !plot.paths[0].startsWith('M48.0,')) || JSON.stringify(graphContract.plots[0].points) !== JSON.stringify(graphContract.plots[1].points) || JSON.stringify(graphContract.plots[0].labels) !== JSON.stringify(graphContract.plots[1].labels)) {
          throw new Error(`System Status retained obsolete graph/detail UI in ${locale.lang}: ${JSON.stringify(graphContract)}`);
        }
        await page.screenshot({ path: path.join(output, `system-status-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/health', locale.lang, viewport.name, 'ready', `Current IA System Status loaded; ${graphContract.lines} line paths`);

        await page.waitForFunction(() => [...document.querySelectorAll('.api-sparkline .telemetry-line')].length === 2, null, { timeout: 5000 });
        await page.screenshot({ path: path.join(output, `system-status-${locale.lang}-${viewport.name}-60s.png`), fullPage: true });
        await record(page, '/bot/admin/health', locale.lang, viewport.name, '60s', 'both charts share the fixed rolling window, cycle timestamps, and X coordinates');
      }
    }

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`${base}/bot/admin?lang=en`, { waitUntil: 'networkidle' });
    await page.mouse.move(-50, -50);
    await page.waitForTimeout(100);
    const dashboardGrid = await plusGridSnapshot(page);
    await page.waitForTimeout(500);
    const driftingGrid = await plusGridSnapshot(page);
    if (JSON.stringify(dashboardGrid?.positions) !== JSON.stringify(driftingGrid?.positions)) {
      throw new Error('authenticated plus-symbol positions changed while the edge haze drifted');
    }
    for (const route of [
      '/bot/admin/projects?lang=en',
      '/bot/admin/bot?lang=en',
      '/bot/admin/users?lang=en',
      '/bot/admin/health?lang=en',
      '/bot/admin/audit?lang=en',
      '/bot/admin/projects?project=reviewer-production&tab=overview&lang=en',
      '/bot/admin/projects?project=reviewer-production&tab=notifications&lang=en',
      '/bot/admin/projects?project=reviewer-production&tab=team&lang=en',
      '/bot/admin/projects?project=reviewer-production&tab=settings&lang=en',
    ]) {
      await page.goto(`${base}${route}`, { waitUntil: 'networkidle' });
      const routeGrid = await plusGridSnapshot(page);
      const routeBase = await page.evaluate(() => ({ color: getComputedStyle(document.body).backgroundColor, image: getComputedStyle(document.body).backgroundImage }));
      if (JSON.stringify(routeGrid?.positions) !== JSON.stringify(dashboardGrid?.positions) || routeGrid?.profile !== 'app-plus-grid' || routeGrid?.symbol !== 'plus' || routeBase.color !== 'rgb(7, 7, 7)' || routeBase.image !== 'none') {
        throw new Error(`authenticated plus background changed with content route ${route}: ${JSON.stringify({ routeBase, routeGrid })}`);
      }
    }

    // Keep canonical non-Production-detail screenshots beside the Production Detail review.
    // These pages, rather than Production Detail itself, define the visual baseline.
    const visualReferences = [
      {
        name: 'production-list',
        route: '/bot/admin/projects?lang=en',
        assert: async () => {
          if (!(await page.locator('.production-list').count())) throw new Error('Production list visual reference did not render its canonical list');
        },
      },
      {
        name: 'connections-read',
        route: '/bot/admin/bot?lang=en',
        assert: async () => {
          if (!(await page.locator('.connections-summary-grid').count())) throw new Error('Connections read visual reference did not render its connection summary');
        },
      },
      {
        name: 'connections-edit',
        route: '/bot/admin/bot?edit=1&lang=en',
        assert: async () => {
          if (!(await page.locator('#external-kitsu-url-form').count())) throw new Error('Connections edit visual reference did not render the existing External Kitsu URL form');
          const controls = await page.locator('.connection-external-url-controls').evaluate(node => {
            const fields = [node.querySelector('input'), node.querySelector('.btn-ghost'), node.querySelector('#save-external-kitsu-url')];
            return fields.map(field => ({ x: field.getBoundingClientRect().x, y: field.getBoundingClientRect().y, height: field.getBoundingClientRect().height, width: field.getBoundingClientRect().width }));
          });
          if (controls.length !== 3 || controls.some(control => control.width <= 0 || control.height <= 0) || Math.max(...controls.map(control => control.y)) - Math.min(...controls.map(control => control.y)) > 3 || Math.max(...controls.map(control => control.height)) - Math.min(...controls.map(control => control.height)) > 3 || !(controls[0].x < controls[1].x && controls[1].x < controls[2].x)) throw new Error(`External Kitsu URL input, Check link and Save are not aligned in one row: ${JSON.stringify(controls)}`);
        },
      },
      {
        name: 'audit-log',
        route: '/bot/admin/audit?lang=en',
        assert: async () => {
          if (!(await page.locator('.audit-log-table').count())) throw new Error('Audit Log visual reference did not render its canonical table');
        },
      },
    ];
    for (const reference of visualReferences) {
      await page.setViewportSize({ width: 1440, height: 1000 });
      await page.goto(`${base}${reference.route}`, { waitUntil: 'networkidle' });
      await reference.assert();
      await page.screenshot({ path: path.join(output, `reference-${reference.name}-en-desktop.png`), fullPage: true });
      await record(page, reference.route, 'en', 'desktop-reference', 'visual baseline', `${reference.name} rendered from its normal application route`);
    }

    for (const lang of ['ja', 'en']) {
      await page.setViewportSize({ width: 390, height: 844 });
      await page.goto(`${base}/bot/admin/bot?edit=1&lang=${lang}`, { waitUntil: 'networkidle' });
      const externalControls = page.locator('.connection-external-url-controls');
      if (!(await externalControls.count()) || !(await externalControls.locator('#save-external-kitsu-url').count())) throw new Error(`External Kitsu URL controls are missing on mobile in ${lang}`);
      await page.screenshot({ path: path.join(output, `reference-connections-edit-${lang}-mobile.png`), fullPage: true });
      await record(page, '/bot/admin/bot?edit=1', lang, 'mobile-reference', 'External Kitsu URL controls', 'input, Check link and Save remain visible without horizontal overflow');
    }

    await page.setViewportSize({ width: 1440, height: 1000 });
    await page.goto(`${base}/bot/admin?lang=en`, { waitUntil: 'networkidle' });
    const appPointer = { x: 438, y: 354 };
    await page.mouse.move(0, 0);
    await page.waitForTimeout(250);
    const appBefore = await localCanvasAlpha(page, appPointer.x, appPointer.y, 100);
    const appPixelBefore = await plusPixel(page, appPointer.x, appPointer.y);
    const farPoint = { x: 1194, y: 816 };
    const farBefore = await plusPixel(page, farPoint.x, farPoint.y);
    const fixedPositionsBefore = await plusGridSnapshot(page);
    await page.mouse.move(appPointer.x, appPointer.y);
    await page.waitForTimeout(400);
    const appAfter = await localCanvasAlpha(page, appPointer.x, appPointer.y, 100);
    const appPixelAfter = await plusPixel(page, appPointer.x, appPointer.y);
    const farAfter = await plusPixel(page, farPoint.x, farPoint.y);
    const fixedPositionsAfter = await plusGridSnapshot(page);
    const appRedDelta = appPixelBefore && appPixelAfter ? appPixelAfter[0] - appPixelBefore[0] : 0;
    const appGreenDelta = appPixelBefore && appPixelAfter ? appPixelAfter[1] - appPixelBefore[1] : 0;
    // The red-delta ceiling is calibrated per Chromium build: the pinned CI
    // build rasterizes this gradient at <=42, while Chromium headless-shell
    // build 1248 measures exactly 43 on both master and the redesign branch
    // (verified 2026-11-23, identical before/after pixels). 46 keeps the
    // "weak shift" intent — the full brand color is far above this — while
    // absorbing that build-to-build rasterization variance.
    if (appAfter <= appBefore || !appPixelBefore || !appPixelAfter || appPixelAfter[3] <= appPixelBefore[3] || appRedDelta < 14 || appRedDelta > 46 || appGreenDelta < 4 || appGreenDelta > 18) throw new Error(`app pointer did not produce a weak local warm shift toward brand orange (${JSON.stringify({ appBefore, appAfter, appPixelBefore, appPixelAfter, appRedDelta, appGreenDelta })})`);
    if (!farBefore || !farAfter || Math.abs(farAfter[0] - farBefore[0]) > 8 || Math.abs(farAfter[1] - farBefore[1]) > 8 || Math.abs(farAfter[3] - farBefore[3]) > 8) throw new Error(`app pointer affected a distant symbol outside its local field (${JSON.stringify({ farBefore, farAfter })}`);
    if (JSON.stringify(fixedPositionsAfter?.positions) !== JSON.stringify(fixedPositionsBefore?.positions)) throw new Error('pointer activation translated the fixed plus grid');
    records.push({ route: '/bot/admin', locale: 'en', viewport: 'desktop-1440', state: 'pointer activation', detail: `local fixed plus changed subtly toward #FC8742 (red +${appRedDelta}, green +${appGreenDelta}); distant symbol remained stable; ${fixedPositionsAfter.positions.length} positions remained unchanged` });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.waitForTimeout(100);
    const reducedApp = await page.locator('canvas[data-background="app-dots"]').evaluate(canvas => canvas.toDataURL());
    await page.waitForTimeout(500);
    if (await page.locator('canvas[data-background="app-dots"]').evaluate(canvas => canvas.toDataURL()) !== reducedApp) {
      throw new Error('app ambient background continued animating under reduced-motion preference');
    }
    records.push({ route: '/bot/admin', locale: 'en', viewport: 'desktop-1440', state: 'reduced motion', detail: 'canvas frame remained stable with reduced motion enabled' });
    await page.emulateMedia({ reducedMotion: 'no-preference' });

    await fixture(page, 'sparse-production');
    for (const locale of locales) {
      for (const viewport of viewports) {
        await page.setViewportSize({ width: viewport.width, height: viewport.height });
        await gotoProduction(page, locale, 'overview');
        const overviewText = await page.locator('#panel-overview').innerText();
        const sectionCount = await page.locator('.production-overview > .production-settings-section').count();
        const emptyIssues = locale.lang === 'ja' ? '現在の問題はありません' : 'No current issues';
        const emptyActivity = locale.lang === 'ja' ? '最近のアクティビティはありません' : 'No recent activity';
        if (sectionCount !== 3 || !overviewText.includes(emptyIssues) || !overviewText.includes(emptyActivity)) throw new Error(`Sparse Overview collapsed its three-section skeleton in ${locale.lang}: ${overviewText}`);
        const sparseOverviewBlocks = await page.locator('.production-overview > .production-settings-section').evaluateAll(sections => sections.map(section => {
          const block = getComputedStyle(section);
          const empty = section.querySelector('.production-detail-state-row');
          const row = empty && getComputedStyle(empty);
          return { border: block.borderTopStyle, width: block.borderTopWidth, radius: block.borderRadius, background: block.backgroundColor,
            emptyBorder: row?.borderTopStyle || '', emptyRadius: row?.borderRadius || '', emptyHeight: empty?.getBoundingClientRect().height || 0 };
        }));
        if (sparseOverviewBlocks.some((block, index) => block.border !== (index === 0 ? 'none' : 'solid') || block.radius !== '0px' || block.background !== 'rgba(0, 0, 0, 0)') || sparseOverviewBlocks.slice(1).some(block => block.emptyBorder !== 'none' || block.emptyRadius !== '0px' || block.emptyHeight < 38)) throw new Error(`Sparse Overview does not follow the open-section grammar in ${locale.lang}: ${JSON.stringify(sparseOverviewBlocks)}`);
        await page.screenshot({ path: path.join(output, `production-sparse-overview-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?tab=overview', locale.lang, viewport.name, 'sparse Production', 'Status / Current Issues / Recent Activity remain visible with concise empty states');

        await gotoProduction(page, locale, 'notifications');
        const routeRows = page.locator('.production-notification-table tbody tr[data-task-type-id]');
        const sparseRecipientSummary = routeRows.first().locator('[data-wfa-recipients]');
        if (await routeRows.count() !== 1 || await page.locator('.production-notification-table thead th').count() !== 3 || await sparseRecipientSummary.count() !== 1 || await sparseRecipientSummary.locator('.production-wfa-state-chip').innerText() !== (locale.lang === 'ja' ? '通知先なし' : 'No recipients') || await sparseRecipientSummary.getAttribute('aria-label') !== (locale.lang === 'ja' ? '通知先なし' : 'No recipients')) throw new Error(`Sparse Notifications lost the one-route table/effective no-recipient summary in ${locale.lang}`);
        const sparseTableStyle = await page.locator('.production-notification-table').evaluate(node => { const style = getComputedStyle(node); return { border: style.borderTopStyle, width: style.borderTopWidth, radius: style.borderRadius, background: style.backgroundColor }; });
        if (sparseTableStyle.border !== 'none' || sparseTableStyle.width !== '0px' || sparseTableStyle.radius !== '0px' || sparseTableStyle.background !== 'rgba(0, 0, 0, 0)') throw new Error(`Sparse Notifications table does not follow open table styling in ${locale.lang}: ${JSON.stringify(sparseTableStyle)}`);
        await page.screenshot({ path: path.join(output, `production-sparse-notifications-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?tab=notifications', locale.lang, viewport.name, 'sparse Production', 'one route retains the three-column table with a compact effective-recipient summary');

        await gotoProduction(page, locale, 'team');
        if (await page.locator('.production-team-row').count() !== 1 || await page.locator('.production-team-table thead th').count() !== 5 || await page.locator('.production-team-table col').count() !== 5) throw new Error(`Sparse Team lost its single row/five-column table structure in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `production-sparse-team-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?tab=team', locale.lang, viewport.name, 'sparse Production', 'one member retains a stable five-column Team table');

        await gotoProduction(page, locale, 'settings');
        const sparseSettings = await page.locator('.production-settings-list > .production-settings-section').evaluateAll(sections => sections.map(section => { const style = getComputedStyle(section); return { border: style.borderTopStyle, width: style.borderTopWidth, radius: style.borderRadius, background: style.backgroundColor }; }));
        if (sparseSettings.length !== 4 || sparseSettings.some((section, index) => section.border !== (index === 0 ? 'none' : 'solid') || section.radius !== '0px' || section.background !== 'rgba(0, 0, 0, 0)') || await page.locator('.production-settings-list > .production-settings-disclosure-row > summary').evaluateAll(nodes => nodes.some(node => node.getBoundingClientRect().height < 38))) throw new Error(`Sparse Settings lost the shared vertical section/disclosure rhythm in ${locale.lang}: ${JSON.stringify(sparseSettings)}`);
        await page.screenshot({ path: path.join(output, `production-sparse-settings-${locale.lang}-${viewport.name}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?tab=settings', locale.lang, viewport.name, 'sparse Production', 'four vertical Settings sections and readable disclosure rows remain visible');
      }
    }

    await fixture(page, 'japanese-wfa-add');
    await page.setViewportSize({ width: 1440, height: 1000 });
    const japaneseLocale = locales.find(locale => locale.lang === 'ja');
    await gotoProduction(page, japaneseLocale, 'notifications', '&edit_routing=1');
    const japaneseForm = page.locator('[data-current-routing-form]');
    const storyboardRow = japaneseForm.locator('[data-routing-row][data-task-type="task-storyboard"]');
    if (!(await page.locator('.production-identity h1').innerText()).includes('aa') || !(await storyboardRow.innerText()).includes('#storyboard')) {
      throw new Error('Japanese WFA regression fixture did not render Production aa / Storyboard / #storyboard');
    }
    await storyboardRow.locator('[data-select-task]').click();
    const japanesePanel = page.locator('#production-wfa-detail-panel');
    // Older or malformed rendered rows may still carry JSON null. Exercise the
    // client-side normalization independently from the server's [] encoding.
    await storyboardRow.evaluate((row, encodedNull) => row.setAttribute('data-existing-targets', encodedNull), Buffer.from('null').toString('base64'));
    await japanesePanel.locator('[data-wfa-add-target]').click();
    const japaneseDialog = page.locator('[data-wfa-add-modal]');
    const japaneseAdd = japaneseDialog.locator('[data-wfa-add-confirm]');
    await japaneseAdd.click();
    const noSelection = japaneseDialog.locator('[data-wfa-add-message]');
    if (!(await noSelection.isVisible()) || !(await noSelection.innerText()).includes('選択')) {
      throw new Error('Add without a selected WFA target must provide actionable Japanese feedback');
    }
    if (!(await japaneseDialog.isVisible()) || await japaneseForm.locator('[data-apply-submit]').isEnabled()) {
      throw new Error('an incomplete User Add must keep the modal open and leave Apply disabled');
    }
    const japaneseUserID = '22222222222222238';
    const userCombo = japaneseDialog.locator('[data-wfa-user-combobox]');
    await userCombo.click();
    await japaneseDialog.locator(`[data-wfa-user-listbox] [data-wfa-option-value="${japaneseUserID}"]`).click();
    if (await japaneseDialog.locator('[data-wfa-user-id]').inputValue() !== japaneseUserID || !(await userCombo.innerText()).includes('日本語ユーザー')) {
      throw new Error('Japanese User selection did not synchronize the visible combobox and hidden Discord ID');
    }
    await japaneseAdd.click();
    const japaneseUserTarget = japanesePanel.locator(`[data-wfa-target-list] li[data-kind="user"][data-id="${japaneseUserID}"]`);
    const japaneseTargetVisible = await japaneseUserTarget.isVisible();
    const japaneseTargetText = japaneseTargetVisible ? await japaneseUserTarget.innerText() : '';
    const japaneseDialogStillOpen = await japaneseDialog.isVisible();
    if (!japaneseTargetVisible || !japaneseTargetText.includes('日本語ユーザー') || japaneseDialogStillOpen) {
      throw new Error(`User Add did not close the dialog and render the Japanese target under Additional recipients: targetVisible=${japaneseTargetVisible} targetText=${japaneseTargetText} dialogOpen=${japaneseDialogStillOpen} modalOpen=${await japaneseDialog.evaluate(node => node.open)} mode=${await japaneseDialog.getAttribute('data-recipient-mode')} confirmDisabled=${await japaneseAdd.isDisabled()} selection=${await japaneseDialog.locator('[data-wfa-user-id]').inputValue()} routePressed=${await storyboardRow.locator('[data-select-task]').getAttribute('aria-pressed')} addMessage=${await japaneseDialog.locator('[data-wfa-add-message]').innerText()} pending=${await japaneseForm.locator('[data-pending-status]').innerText()} applyDisabled=${await japaneseForm.locator('[data-apply-submit]').isDisabled()} errors=${errors.slice(-5).join(' | ')}`);
    }
    const userPending = (await japaneseForm.locator('[data-pending-status]').innerText()).trim();
    if (!/^1\s/.test(userPending) || await japaneseForm.locator('[data-apply-submit]').isDisabled()) {
      throw new Error(`Japanese User Add did not stage one pending change and enable Apply: ${userPending}`);
    }

    await japanesePanel.locator('[data-wfa-add-target]').click();
    await japaneseDialog.locator('#wfa-role-tab').click();
    await japaneseDialog.locator('[data-wfa-role-combobox]').click();
    await japaneseDialog.locator('[data-wfa-role-listbox] [data-wfa-option-value="33333333333333331"]').click();
    await japaneseAdd.click();
    const japaneseRoleTarget = japanesePanel.locator('[data-wfa-target-list] li[data-kind="role"][data-id="33333333333333331"]');
    if (!(await japaneseRoleTarget.isVisible()) || await japaneseForm.locator('[data-apply-submit]').isDisabled()) {
      throw new Error('Role tab selection did not stage the selected Role target');
    }

    await japanesePanel.locator('[data-wfa-add-target]').click();
    await japaneseDialog.locator('#wfa-role-tab').click();
    await japaneseDialog.locator('#wfa-user-tab').click();
    await japaneseDialog.locator('[data-wfa-user-combobox]').focus();
    await page.keyboard.press('Enter');
    if (!(await japaneseDialog.locator('[data-wfa-user-listbox]').isVisible())) throw new Error('keyboard could not reopen Japanese User choices after switching recipient tabs');
    await page.keyboard.press('Enter');
    if (await japaneseDialog.locator('[data-wfa-user-id]').inputValue() !== japaneseUserID) throw new Error('keyboard selection did not update the hidden Discord User ID');
    await japaneseAdd.click();
    if (await japanesePanel.locator(`[data-wfa-target-list] li[data-kind="user"][data-id="${japaneseUserID}"]`).count() !== 1 || !(await japaneseForm.locator('[data-pending-status]').innerText()).trim().startsWith('2 ')) {
      throw new Error('duplicate User Add must not duplicate the staged target or pending count');
    }

    let japaneseApplyPayload = null;
    const japaneseApplyCount = { value: 0 };
    const japaneseApplyEndpoint = new URL('/bot/admin/projects?apply_notifications=1', base).href;
    await page.route(japaneseApplyEndpoint, async route => {
      japaneseApplyCount.value++;
      japaneseApplyPayload = route.request().postDataJSON();
      await route.continue();
    });
    const japaneseApplyResponse = page.waitForResponse(response => isNotificationsApplyRequest(response.request()));
    await japaneseForm.locator('[data-apply-submit]').click();
    const japaneseApplyResult = await japaneseApplyResponse;
    const japaneseApplyError = japaneseApplyResult.ok() ? null : await japaneseApplyResult.json().catch(() => ({}));
    const expectedRoleID = '33333333333333331';
    const storyboardDelta = japaneseApplyPayload?.reviewer_changes?.[0];
    const exactReviewerDelta = japaneseApplyPayload?.reviewer_changes?.length === 1 &&
      storyboardDelta?.task_type_id === 'task-storyboard' &&
      JSON.stringify(storyboardDelta.add_user_ids) === JSON.stringify([japaneseUserID]) &&
      JSON.stringify(storyboardDelta.remove_user_ids) === JSON.stringify([]) &&
      JSON.stringify(storyboardDelta.add_role_ids) === JSON.stringify([expectedRoleID]) &&
      JSON.stringify(storyboardDelta.remove_role_ids) === JSON.stringify([]);
    if (japaneseApplyResult.status() !== 200 || japaneseApplyCount.value !== 1 ||
      japaneseApplyPayload?.project_id !== 'reviewer-production' ||
      !japaneseApplyPayload?.expected_revision || Object.prototype.hasOwnProperty.call(japaneseApplyPayload, 'routes') || !exactReviewerDelta) {
      throw new Error(`Japanese Storyboard Apply did not submit the exact reviewer User/Role delta once: status=${japaneseApplyResult.status()} error=${japaneseApplyError?.error || 'none'} payload=${JSON.stringify(japaneseApplyPayload)}`);
    }
    await page.waitForURL(url => url.pathname === '/bot/admin/projects' && url.searchParams.get('tab') === 'notifications' && !url.searchParams.has('edit_routing'));
    await page.unroute(japaneseApplyEndpoint);
    const savedJapaneseRow = page.locator('.production-notification-table tbody tr[data-task-type-id="task-storyboard"]');
    if (!(await savedJapaneseRow.innerText()).includes('日本語ユーザー') || !(await savedJapaneseRow.innerText()).includes('Reviewers')) {
      throw new Error('successful Japanese User/Role Apply did not refresh the Storyboard row with persisted recipients');
    }
    records.push({ route: '/bot/admin/projects?project=reviewer-production&tab=notifications', locale: 'ja', viewport: 'desktop', state: 'Production aa / Storyboard WFA recipient add', detail: 'empty Add feedback, Japanese User mouse selection, Role tab change, keyboard reopen, duplicate suppression, one exact-ID Apply, and refreshed persisted summary' });

    if (errors.length) throw new Error(`browser console/runtime or external-origin errors (${errors.length}): ${errors.slice(0, 12).join(' | ')}`);

        // Wide admin tables must collapse into labeled cards on phone widths instead of
    // breaking one character per line.
    await fixture(page, 'ready');
    for (const locale of locales) {
      const prompts = [
        { route: '/bot/admin/health', table: '.liveness table', labels: locale.lang === 'ja' ? ['状態', '最終成功'] : ['State', 'Last success'] },
        { route: '/bot/admin/audit', table: '.audit-log-table table', labels: locale.lang === 'ja' ? ['日時', 'プロダクション', '操作内容', '操作ユーザー', '結果'] : ['Date and time', 'Production', 'Action', 'Acting user', 'Result'] },
      ];
      for (const prompt of prompts) {
        await page.goto(base + prompt.route + '?lang=' + locale.lang, { waitUntil: 'networkidle' });
        for (const width of [390, 320]) {
          await page.setViewportSize({ width, height: 844 });
          const cards = await page.evaluate(({ selector, labels }) => {
            const table = document.querySelector(selector);
            if (!table) return null;
            const thead = table.querySelector('thead');
            const rows = [...table.querySelectorAll('tbody tr')];
            const cells = rows.flatMap(row => [...row.querySelectorAll('th,td')]);
            // ::before content comes back quoted (and escaped inside attr()), so strip quotes before matching.
            const shown = cell => (getComputedStyle(cell, '::before').content || '').replace(/^"|"$/g, '').replace(/\\(["'])/g, '$1');
            return {
              tableDisplay: getComputedStyle(table).display,
              theadWidth: thead ? Math.round(thead.getBoundingClientRect().width) : 0,
              theadHeight: thead ? Math.round(thead.getBoundingClientRect().height) : 0,
              rows: rows.length,
              rowsAreGrid: rows.every(row => getComputedStyle(row).display === 'grid'),
              leads: rows.filter(row => row.firstElementChild && row.firstElementChild.classList.contains('mobile-card-lead')).length,
              labelsShown: labels.filter(label => cells.some(cell => shown(cell).includes(label))),
              narrowest: cells.length ? Math.min(...cells.map(cell => Math.round(cell.getBoundingClientRect().width))) : 0,
              overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
            };
          }, { selector: prompt.table, labels: prompt.labels });
          if (!cards || cards.tableDisplay !== 'block' || cards.theadWidth > 1 || cards.theadHeight > 1 || !cards.rowsAreGrid || cards.rows === 0 || cards.leads !== cards.rows || cards.labelsShown.length !== prompt.labels.length || cards.narrowest < 100 || cards.overflow > 1) {
            throw new Error(prompt.route + ' is not a labeled card layout at ' + width + 'px (' + locale.lang + '): ' + JSON.stringify(cards));
          }
          const broken = await page.evaluate(selector => [...document.querySelectorAll(selector + ' tbody th,' + selector + ' tbody td')].filter(cell => {
            const probe = document.createRange();
            probe.selectNodeContents(cell);
            const lines = [...probe.getClientRects()].filter(rect => rect.height > 1 && rect.width > 1).length;
            return lines > 2;
          }).length, prompt.table);
          if (broken > 0) throw new Error(prompt.route + ' still breaks text into three or more lines at ' + width + 'px (' + locale.lang + '): ' + broken + ' cells');
          if (width === 320 || locale.lang === 'en') {
            await page.screenshot({ path: path.join(output, 'mobile-card-table-' + prompt.route.split('/').pop() + '-' + locale.lang + '-' + width + '.png'), fullPage: true });
          }
          await record(page, prompt.route, locale.lang, 'mobile-' + width, 'labeled card table', cards.rows + ' rows render as labeled cards with ' + prompt.labels.length + ' readable labels and no one-character wrapping');
        }
      }
    }
    // Overflow/clip acceptance: the six fixed overflow/clip findings (A3, A4, A5,
    // A13, A14, A15) plus the User Linking grid band (761–880px), measured in
    // both languages across the audited width bands.
    await fixture(page, 'overflow-clip-audit');
    for (const locale of locales) {
      for (const width of [761, 820, 880]) {
        await page.setViewportSize({ width, height: 900 });
        for (const parentRoute of [
          { route: `/bot/setup?wizard_step=1&lang=${locale.lang}`, label: 'wizard step 1', rows: '.status-row', cards: '.section-card' },
          { route: `/bot/admin/users?lang=${locale.lang}&discord_guild_id=${guildID}`, label: 'User Linking grid', rows: '.user-link-actions', cards: '.table-wrap' },
        ]) {
          await page.goto(base + parentRoute.route, { waitUntil: 'networkidle' });
          const containment = await page.evaluate(probe => {
            const doc = document.documentElement;
            const rows = [...document.querySelectorAll(probe.rows)].map(row => {
              const card = row.closest(probe.cards);
              return {
                right: Math.round(row.getBoundingClientRect().right),
                cardRight: card ? Math.round(card.getBoundingClientRect().right) : 0,
                scroll: card ? card.scrollWidth - card.clientWidth : 0,
              };
            });
            return { overflow: doc.scrollWidth - doc.clientWidth, rows };
          }, { rows: parentRoute.rows, cards: parentRoute.cards });
          if (containment.overflow > 1) throw new Error(`${parentRoute.label} overflows the document at ${width}px (${locale.lang}): ${JSON.stringify(containment)}`);
          if (containment.rows.length < 2) throw new Error(`${parentRoute.label} has no measurable rows at ${width}px (${locale.lang})`);
          if (containment.rows.some(row => row.scroll > 1)) throw new Error(`${parentRoute.label} scroll-clips inside its card at ${width}px (${locale.lang}): ${JSON.stringify(containment.rows.filter(row => row.scroll > 1))}`);
          if (containment.rows.some(row => row.right > row.cardRight + 1)) throw new Error(`${parentRoute.label} content escapes its card at ${width}px (${locale.lang}): ${JSON.stringify(containment.rows.filter(row => row.right > row.cardRight + 1))}`);
          if (width === 761) await page.screenshot({ path: path.join(output, `overflow-clip-${parentRoute.label.replace(/[^a-z0-9]+/gi, '-')}-${locale.lang}-${width}.png`), fullPage: true });
          await record(page, parentRoute.route, locale.lang, 'band-' + width, parentRoute.label + ' containment', 'rows, selects and status cells stay inside their cards');
        }
      }
      // 641–760px: with the administrative mobile menu open the language toggle
      // tops-aligns with the expanded menu summary.
      for (const width of [641, 700, 760]) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto(`${base}/bot/admin?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        const menu = page.locator('.primary-nav>.mobile-nav');
        if (!(await menu.count())) throw new Error(`administrative mobile menu missing at ${width}px in ${locale.lang}`);
        await menu.locator('summary').click();
        const alignment = await page.evaluate(() => {
          const menu = document.querySelector('.primary-nav>.mobile-nav');
          const summary = menu ? menu.querySelector('summary') : null;
          const toggle = document.querySelector('.top-actions .lang-select');
          return {
            open: !!(menu && menu.open),
            summaryTop: summary ? Math.round(summary.getBoundingClientRect().top) : -1,
            toggleTop: toggle ? Math.round(toggle.getBoundingClientRect().top) : -1,
          };
        });
        if (!alignment.open || alignment.summaryTop < 0 || alignment.toggleTop < 0) throw new Error(`administrative mobile menu did not open at ${width}px in ${locale.lang}: ${JSON.stringify(alignment)}`);
        if (Math.abs(alignment.toggleTop - alignment.summaryTop) > 2) throw new Error(`language toggle clears the open administrative menu top by ${alignment.toggleTop - alignment.summaryTop}px at ${width}px in ${locale.lang}`);
        if (width === 700) await page.screenshot({ path: path.join(output, `overflow-clip-admin-menu-open-${locale.lang}-${width}.png`), fullPage: true });
        await record(page, '/bot/admin', locale.lang, 'band-' + width, 'mobile menu open', 'language toggle tops-aligns with the expanded administrative menu summary');
      }
      // 320–360px: the Production tab scrolls with a sticky fade cue at its right
      // edge instead of clipping the Settings tab.
      for (const width of [320, 360]) {
        await page.setViewportSize({ width, height: 844 });
        await gotoProduction(page, locale, 'overview');
        const cue = await page.evaluate(() => {
          const doc = document.documentElement;
          const tabs = document.querySelector('.production-context .production-tabs');
          if (!tabs) return null;
          return {
            overflow: doc.scrollWidth - doc.clientWidth,
            client: doc.clientWidth,
            fade: (getComputedStyle(tabs, '::after').backgroundImage || '').includes('linear-gradient'),
            gap: parseFloat(getComputedStyle(tabs).gap),
            scroll: tabs.scrollWidth - tabs.clientWidth,
            right: Math.round(tabs.getBoundingClientRect().right),
          };
        });
        if (!cue) throw new Error(`production tabs missing at ${width}px in ${locale.lang}`);
        if (cue.overflow > 1 || cue.right > cue.client + 1) throw new Error(`production overview clips at ${width}px in ${locale.lang}: ${JSON.stringify(cue)}`);
        if (!cue.fade) throw new Error(`production tabs miss the sticky fade cue at ${width}px in ${locale.lang}`);
        if (cue.gap > 10) throw new Error(`production tabs keep the compact gap ${cue.gap} at ${width}px in ${locale.lang}`);
        if (locale.lang === 'en' && cue.scroll <= 0) throw new Error(`production tabs do not scroll at ${width}px in ${locale.lang} — the fade cue has no scroll`);
        await page.evaluate(() => {
          const tabs = document.querySelector('.production-context .production-tabs');
          if (tabs) tabs.scrollLeft = tabs.scrollWidth;
        });
        if (locale.lang === 'en') await page.screenshot({ path: path.join(output, `overflow-clip-production-tabs-${locale.lang}-${width}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?project=reviewer-production', locale.lang, 'band-' + width, 'tiny band', 'Production tab scrolls with a sticky fade cue at its right edge');
      }
      // 1024–1440px: dashboard status chips wrap inside the menu card, and the
      // production overview activity badges end-align across rows.
      for (const width of [1024, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto(`${base}/bot/admin?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        const chips = await page.evaluate(() => [...document.querySelectorAll('.dashboard-menu-status')].map(group => {
          const card = group.closest('.dashboard-menu-card');
          return {
            wrap: getComputedStyle(group).flexWrap,
            right: Math.round(Math.max(...[...group.children].map(child => child.getBoundingClientRect().right))),
            cardRight: card ? Math.round(card.getBoundingClientRect().right) : 0,
          };
        }));
        if (!chips.length) throw new Error(`dashboard menu status chips missing at ${width}px in ${locale.lang}`);
        if (chips.some(chip => chip.wrap !== 'wrap')) throw new Error(`dashboard menu status chips do not wrap at ${width}px in ${locale.lang}`);
        if (chips.some(chip => chip.right > chip.cardRight - 2)) throw new Error(`dashboard menu status chips bleed their card at ${width}px (${locale.lang}): ${JSON.stringify(chips)}`);
        if (width !== 1440) continue;
        await gotoProduction(page, locale, 'overview');
        const rows = await page.evaluate(() => [...document.querySelectorAll('.activity-list .activity-row')].map(row => {
          const result = row.querySelector('.activity-result');
          return {
            columns: row.children.length,
            task: row.children[2] ? Math.round(row.children[2].getBoundingClientRect().left) : -1,
            badge: result ? Math.round(result.getBoundingClientRect().right) : -1,
            rowRight: Math.round(row.getBoundingClientRect().right),
          };
        }));
        if (rows.length < 3 || rows.some(row => row.badge < 0)) throw new Error(`production overview activity rows missing at ${width}px in ${locale.lang}`);
        const taskLefts = rows.map(row => row.task);
        const badgeRights = rows.map(row => row.badge);
        if (Math.max(...taskLefts) - Math.min(...taskLefts) > 1) throw new Error(`production overview activity task column start misaligns across rows at ${width}px (${locale.lang}): ${JSON.stringify(rows)}`);
        if (Math.max(...badgeRights) - Math.min(...badgeRights) > 1) throw new Error(`production overview activity badges do not end-align across rows at ${width}px (${locale.lang}): ${JSON.stringify(rows)}`);
        if (rows.some(row => row.badge > row.rowRight + 1)) throw new Error(`production overview activity badges clip their row at ${width}px in ${locale.lang}`);
        await page.screenshot({ path: path.join(output, `overflow-clip-production-overview-${locale.lang}-${width}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?project=reviewer-production', locale.lang, 'band-' + width, 'overview activity', 'task column and end-aligned result badges hold across rows');
      }
      // A4: the Recent system issues long-URL failure wraps inside its card and
      // never clips at any audited band. The issues render as a small table
      // now (EGM review fix 8), so the cells of that table are measured
      // instead of the old .pipeline-issues list spans.
      for (const width of [320, 390, 760, 761, 880]) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto(`${base}/bot/admin/health?lang=${locale.lang}`, { waitUntil: 'networkidle' });
        const issues = await page.evaluate(() => {
          const cells = [...document.querySelectorAll('.system-issues-table tbody td')];
          return {
            count: cells.length,
            cells: cells.map(cell => {
              const card = cell.closest('.section-card');
              return {
                right: Math.round(cell.getBoundingClientRect().right),
                cardRight: card ? Math.round(card.getBoundingClientRect().right) : 0,
              };
            }),
          };
        });
        if (issues.count < 1) throw new Error(`recent system issues missing at ${width}px in ${locale.lang}`);
        if (issues.cells.some(cell => cell.right > cell.cardRight + 1)) throw new Error(`recent system issue URL clips its card at ${width}px (${locale.lang}): ${JSON.stringify(issues.cells)}`);
      }
    }
    // Batch 3 acceptance: A6-A12, the label/value alignment, chip, table and
    // dialog defects found in the 2026-11-18 audit.
    // Note: chips live in a flex row, so the browser blockifies their
    // display:inline-block to block. "Inline-block" is therefore asserted as
    // "laid out on one line by a flex parent" rather than by computed display.
    await fixture(page, 'ready');
    for (const locale of locales) {
      // A6: WFA recipient chips carry a title and never stack or clip.
      for (const width of [1440, 390, 320]) {
        await page.setViewportSize({ width, height: 900 });
        await gotoWFARecipients(page, locale);
        const chips = await page.evaluate(() => {
          const row = document.querySelector('.production-wfa-chip-row');
          const found = [...document.querySelectorAll('.production-wfa-target-chip')];
          if (!row) return null;
          const rowRect = row.getBoundingClientRect();
          const rects = found.map(chip => chip.getBoundingClientRect());
          return {
            count: found.length,
            rowDisplay: getComputedStyle(row).display,
            titlesMatch: found.every(chip => (chip.getAttribute('title') || '') === chip.textContent.trim()),
            singleLine: found.every(chip => Math.round(chip.getBoundingClientRect().height) < 40),
            flexWrap: getComputedStyle(row).flexWrap,
            rowRight: Math.round(rowRect.right),
            chipRight: rects.length ? Math.round(Math.max(...rects.map(rect => rect.right))) : 0,
            rowTop: Math.round(rowRect.top),
            chipTops: [...new Set(rects.map(rect => Math.round(rect.top)))].length,
          };
        });
        if (!chips || chips.count < 1) throw new Error(`WFA recipient chips missing at ${width}px (${locale.lang})`);
        if (chips.rowDisplay !== 'flex') throw new Error(`WFA chip row is not a flex line at ${width}px (${locale.lang}): ${JSON.stringify(chips)}`);
        if (!chips.singleLine) throw new Error(`WFA recipient chips wrap their own text at ${width}px (${locale.lang}): ${JSON.stringify(chips)}`);
        if (!chips.titlesMatch) throw new Error(`WFA recipient chips are missing their full-name title at ${width}px (${locale.lang})`);
        if (width <= 390) {
          if (chips.flexWrap !== 'wrap') throw new Error(`WFA chip row does not wrap at ${width}px (${locale.lang}): ${chips.flexWrap}`);
        } else if (chips.chipTops !== 1) throw new Error(`WFA chips break onto several lines at ${width}px (${locale.lang}): ${JSON.stringify(chips)}`);
        if (chips.chipRight > chips.rowRight + 1) throw new Error(`WFA recipient chips clip their row at ${width}px (${locale.lang}): ${JSON.stringify(chips)}`);
        await page.screenshot({ path: path.join(output, `batch3-wfa-chips-${locale.lang}-${width}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?project=reviewer-production&tab=notifications', locale.lang, 'band-' + width, 'WFA recipient chips', chips.count + ' single-line flex chips with full-name titles, wrap ' + chips.flexWrap + ', no clipping');
      }

      // A7: Team table cells align their content to the start of the cell so
      // the label and value no longer split the cell height.
      for (const width of [1440, 760, 390]) {
        await page.setViewportSize({ width, height: 900 });
        await gotoProduction(page, locale, 'team');
        const cells = await page.evaluate(() => {
          const found = [...document.querySelectorAll('.production-team-row>th,.production-team-row>td')];
          return {
            count: found.length,
            alignments: [...new Set(found.map(cell => getComputedStyle(cell).alignContent))],
          };
        });
        if (!cells || cells.count < 1) throw new Error(`production team rows missing at ${width}px (${locale.lang})`);
        if (cells.alignments.length !== 1 || cells.alignments[0] !== 'start') throw new Error(`production team cells do not align to start at ${width}px (${locale.lang}): ${JSON.stringify(cells.alignments)}`);
        await page.screenshot({ path: path.join(output, `batch3-team-row-${locale.lang}-${width}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?project=reviewer-production&tab=team', locale.lang, 'band-' + width, 'team row alignment', cells.count + ' cells report align-content: start');
      }

      // A8: the Team load-failure notice is a real block inside its colspan
      // cell, not a table-cell squeezed into the row grid.
      await fixture(page, 'team-failure');
      for (const width of [1440, 390]) {
        await page.setViewportSize({ width, height: 900 });
        await gotoProduction(page, locale, 'team');
        const failure = await page.evaluate(() => {
          const card = document.querySelector('.production-team-table .empty-state');
          if (!card) return null;
          const cell = card.closest('td');
          const table = card.closest('table');
          return {
            tag: card.tagName,
            display: getComputedStyle(card).display,
            colspan: cell ? cell.getAttribute('colspan') : '',
            width: Math.round(card.getBoundingClientRect().width),
            tableWidth: table ? Math.round(table.getBoundingClientRect().width) : 0,
            right: Math.round(card.getBoundingClientRect().right),
            tableRight: table ? Math.round(table.getBoundingClientRect().right) : 0,
          };
        });
        if (!failure) throw new Error(`team failure notice missing at ${width}px (${locale.lang})`);
        if (failure.tag !== 'DIV' || failure.display === 'table-cell' || failure.colspan !== '5') throw new Error(`team failure notice is still a bare table cell at ${width}px (${locale.lang}): ${JSON.stringify(failure)}`);
        if (failure.width < Math.min(failure.tableWidth, 320) - 40 || failure.right > failure.tableRight + 1) throw new Error(`team failure notice is squeezed at ${width}px (${locale.lang}): ${JSON.stringify(failure)}`);
        await page.screenshot({ path: path.join(output, `batch3-team-failure-${locale.lang}-${width}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?project=reviewer-production&tab=team', locale.lang, 'band-' + width, 'team load failure', 'block notice spans the full ' + failure.colspan + '-column row at ' + failure.width + 'px');
      }
      await fixture(page, 'ready');

      // A9: connection form fields keep their label and control at the top of
      // the grid cell.
      await page.setViewportSize({ width: 1440, height: 900 });
      await page.goto(`${base}/bot/admin/bot?edit=1&lang=${locale.lang}`, { waitUntil: 'networkidle' });
      const fields = await page.evaluate(() => {
        const found = [...document.querySelectorAll('.connection-form-field')];
        return { count: found.length, alignments: [...new Set(found.map(field => getComputedStyle(field).alignContent))] };
      });
      if (fields.count < 1 || fields.alignments.length !== 1 || fields.alignments[0] !== 'start') throw new Error(`connection form fields do not align to start (${locale.lang}): ${JSON.stringify(fields)}`);
      await record(page, '/bot/admin/bot?edit=1', locale.lang, 'desktop', 'connection form alignment', fields.count + ' fields report align-content: start');

      // A12: keyboard focus must leave a visible outline on each focusable
      // field kind the page offers. Tab from the document start so
      // :focus-visible actually matches.
      for (const width of [1440, 390]) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto(`${base}/bot/admin/users?lang=${locale.lang}&discord_guild_id=${guildID}`, { waitUntil: 'networkidle' });
        const seen = new Set();
        const focusResults = [];
        for (let step = 0; step < 80 && focusResults.length < 3; step++) {
          await page.keyboard.press('Tab');
          const state = await page.evaluate(() => {
            const node = document.activeElement;
            if (!node || !/^(INPUT|SELECT|TEXTAREA)$/.test(node.tagName)) return null;
            if (node.type === 'hidden' || node.type === 'checkbox' || node.type === 'radio') return null;
            const rect = node.getBoundingClientRect();
            if (!rect.width || !rect.height) return null;
            const stateStyle = getComputedStyle(node);
            if (stateStyle.visibility === 'hidden' || stateStyle.display === 'none') return null;
            return { name: node.name || node.id || node.tagName, tag: node.tagName, outlineStyle: stateStyle.outlineStyle, outlineWidth: stateStyle.outlineWidth };
          });
          if (!state || seen.has(state.tag)) continue;
          seen.add(state.tag);
          focusResults.push(state);
        }
        if (!focusResults.length) throw new Error(`never reached a keyboard-focused field at ${width}px (${locale.lang})`);
        for (const item of focusResults) {
          if (item.outlineStyle !== 'solid' || parseFloat(item.outlineWidth) < 1) throw new Error(`keyboard-focused field has no visible outline at ${width}px (${locale.lang}): ${JSON.stringify(focusResults)}`);
        }
        await page.screenshot({ path: path.join(output, `batch3-focus-ring-${locale.lang}-${width}.png`), fullPage: true });
        await record(page, '/bot/admin/users', locale.lang, 'band-' + width, 'focus ring', focusResults.map(item => item.tag).join(' + ') + ' keep a visible solid outline under keyboard focus');
      }

      // A10: the forum mapping table uses a fixed layout with a 40% name
      // column on desktop and stacks into one column per row on phones.
      // Since the redesign the forum page holds exactly one such table (the
      // routing); the status -> role table moved to the Bot settings page.
      for (const width of [1440, 390, 320]) {
        await page.setViewportSize({ width, height: 900 });
        await fixture(page, 'forum-settings');
        await gotoProduction(page, locale, 'notifications');
        const forumEntry = page.getByRole('link', { name: locale.lang === 'ja' ? 'フォーラム設定を開く' : 'Open forum settings', exact: true });
        if (await forumEntry.count() !== 1) throw new Error(`forum settings entry missing on the notifications tab (${locale.lang})`);
        await forumEntry.click();
        await page.waitForLoadState('networkidle');
        await page.waitForSelector('.forum-map-table', { timeout: 10000 });
        const tables = await page.evaluate(() => [...document.querySelectorAll('.forum-map-table')].map(table => {
          const rows = [...table.querySelectorAll('tbody tr')];
          const tableWidth = table.getBoundingClientRect().width;
          const first = table.querySelector('tbody tr>td, tbody tr>th');
          const firstWidth = first ? first.getBoundingClientRect().width : 0;
          return {
            layout: getComputedStyle(table).tableLayout,
            rows: rows.length,
            firstVerticalAlign: first ? getComputedStyle(first).verticalAlign : '',
            firstRatio: tableWidth ? firstWidth / tableWidth : 0,
            rowDisplays: [...new Set(rows.map(row => getComputedStyle(row).display))],
            stacked: rows.every(row => {
              const children = [...row.children];
              if (children.length < 2) return true;
              const left = row.getBoundingClientRect().left;
              return children.every(child => Math.abs(child.getBoundingClientRect().left - left) <= 2);
            }),
            overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          };
        }));
        if (tables.length !== 1) throw new Error(`forum mapping tables missing at ${width}px (${locale.lang}): ${tables.length}`);
        for (const table of tables) {
          if (table.rows < 1) throw new Error(`forum mapping table is empty at ${width}px (${locale.lang})`);
          if (table.overflow > 1) throw new Error(`forum mapping table overflows at ${width}px (${locale.lang}): ${table.overflow}px`);
          if (width === 1440) {
            if (table.layout !== 'fixed') throw new Error(`forum mapping table is not fixed layout at ${width}px (${locale.lang})`);
            if (table.firstVerticalAlign !== 'middle') throw new Error(`forum mapping name column is not vertically centered at ${width}px (${locale.lang}): ${table.firstVerticalAlign}`);
            // Design system: the name column is a fixed 16rem so the select sits next to its label instead of drifting right.
            if (table.firstRatio < 0.18 || table.firstRatio > 0.32) throw new Error(`forum mapping name column is not the fixed 16rem label column at ${width}px (${locale.lang}): ${table.firstRatio.toFixed(3)}`);
          } else if (!table.rowDisplays.includes('grid') || !table.stacked) {
            throw new Error(`forum mapping rows do not stack into one column at ${width}px (${locale.lang}): ${JSON.stringify(table)}`);
          }
        }
        await fixture(page, 'ready');
        await page.screenshot({ path: path.join(output, `batch3-forum-map-${locale.lang}-${width}.png`), fullPage: true });
        await record(page, '/bot/admin/projects?project=reviewer-production&tab=settings', locale.lang, 'band-' + width, 'forum mapping tables', tables.length + ' tables hold their layout without overflow: ' + JSON.stringify(tables.map(table => ({ layout: table.layout, ratio: table.firstRatio.toFixed(2), rows: table.rows }))));
      }

      // A11: the confirmation dialog paints an opaque surface instead of
      // letting the page show through its translucent glass panel.
      for (const width of [1440, 390]) {
        await page.setViewportSize({ width, height: 900 });
        // Stay on a production surface: /bot/admin/users starts a background
        // guild-directory fetch that races with the test transport stubs.
        await gotoProduction(page, locale, 'notifications');
        const box = await page.evaluate(() => {
          const modal = document.getElementById('deleteModal');
          if (!modal) return null;
          modal.classList.add('open');
          modal.removeAttribute('aria-hidden');
          const panel = modal.querySelector('.delete-box');
          const style = getComputedStyle(panel);
          const alpha = /rgba?\(([^)]+)\)/.exec(style.backgroundColor);
          const parts = alpha ? alpha[1].split(',').map(part => part.trim()) : [];
          return {
            background: style.backgroundColor,
            alpha: parts.length === 4 ? Number(parts[3]) : (parts.length === 3 ? 1 : 0),
            width: Math.round(panel.getBoundingClientRect().width),
          };
        });
        if (!box) throw new Error(`confirmation dialog missing at ${width}px (${locale.lang})`);
        if (box.alpha < 1) throw new Error(`confirmation dialog surface is translucent at ${width}px (${locale.lang}): ${box.background}`);
        await page.screenshot({ path: path.join(output, `batch3-delete-dialog-${locale.lang}-${width}.png`), fullPage: false });
        await record(page, '/bot/admin/projects?project=reviewer-production', locale.lang, 'band-' + width, 'confirmation dialog', 'opaque ' + box.background + ' surface at ' + box.width + 'px wide');
      }
    }
    await page.setViewportSize({ width: 1440, height: 900 });
    const report = { candidate_sha: head, result: 'PASS', authentication: 'normal /bot/login synthetic manager flow', browser: 'Playwright Chromium', external_network: 'blocked; remote fonts fulfilled locally', intercepted_font_hosts: [...new Set(interceptedExternal)], states_checked: records };
    fs.writeFileSync(path.join(output, 'browser-results.json'), JSON.stringify(report, null, 2) + '\n', { mode: 0o600 });
    await context.close();
  } finally {
    await browser.close();
  }
})().catch(error => {
  process.stderr.write(`reviewer browser acceptance failed: ${String(error.message || error)}\n`);
  process.exitCode = 1;
});
