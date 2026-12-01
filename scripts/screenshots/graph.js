// Screenshots the page `dp graph` writes, tracing one node, as a PNG.
// Needs Playwright with Chromium; capture.sh skips it when that's missing.
//
// usage: node graph.js PAGE.html OUT.png [TRACE_ID] [light]
const { chromium } = require('playwright');

const [page, out, trace, scheme] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch();
  const tab = await browser.newPage({
    viewport: { width: 1400, height: 800 },
    deviceScaleFactor: 2,
    colorScheme: scheme === 'light' ? 'light' : 'dark',
  });
  const url = new URL('file://' + require('path').resolve(page));
  if (trace) url.searchParams.set('trace', trace);
  await tab.goto(url.href);
  await tab.waitForTimeout(500);
  await tab.screenshot({ path: out, fullPage: true });
  await browser.close();
})();
