// Sets up a new server with the panel: installs the stack, creates the account
// and makes a first site.
const puppeteer = require('puppeteer-core');
const fs = require('fs');
const { execFileSync } = require('child_process');
const { URL, sleep, check, result, scanSecret, totp, get, site, until } = require('./common');

const active = unit => { try { execFileSync('systemctl', ['is-active', '--quiet', unit]); return true; } catch { return false; } };

(async () => {
  await until(() => get(URL), 10000);
  const browser = await puppeteer.launch({
    executablePath: '/usr/bin/chromium',
    args: ['--no-sandbox', '--disable-dev-shm-usage'],
    protocolTimeout: 900000,
  });
  const page = await browser.newPage();
  await page.setViewport({ width: 1280, height: 800, deviceScaleFactor: 2 });
  page.on('pageerror', e => check('no script errors', false, e.message));
  const text = () => page.evaluate(() => document.body.innerText);
  const shot = name => page.screenshot({ path: `/out/${name}.png` });
  const toast = () => page.$eval('#toasts', e => e.textContent);
  const step = async (name, run) => {
    try { await run(); } catch (error) {
      check(name, false, error.message);
      await shot('failed-' + name);
    }
  };
  const install = packages => page.evaluate(async packages => (await fetch('/api/install-stack', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ packages }),
  })).status, packages);

  await step('start', async () => {
    await page.goto(URL, { waitUntil: 'networkidle0' });
    check('missing packages are shown', ((await text()).match(/❌/g) || []).length === 4, await text());
    check('setup cannot be skipped', await page.$eval('#next-button', e => e.disabled));
    check('other packages are refused', await install(['sl']) === 500);
    await shot('install');
  });

  await step('failure', async () => {
    const sources = '/etc/apt/sources.list.d/debian.sources';
    fs.renameSync(sources, '/root/debian.sources');
    await page.click('#install-button');
    const message = await until(toast, 120000);
    await shot('install-failed');
    check('failure is explained', /no installation candidate|Unable to locate/.test(message) && message.length < 300, message);
    check('installing can be tried again', await until(() => page.$eval('#install-button', e => !e.disabled)));
    fs.renameSync('/root/debian.sources', sources);
  });

  await step('install', async () => {
    await page.evaluate(() => { document.getElementById('toasts').innerHTML = ''; });
    await page.click('#install-button');
    await sleep(1000);
    check('button waits', await page.$eval('#install-button', e => e.disabled));
    const failed = await until(async () => (await toast()) || !(await page.$eval('#next-button', e => e.disabled)), 720000);
    check('everything is installed', failed === true, failed);
    await shot('install-done');
    for (const unit of ['nginx', 'php8.2-fpm', 'mariadb', 'cron']) {
      check(`${unit} is running`, await until(() => active(unit), 30000));
    }
    check('installer is closed afterwards', await install(['nginx']) === 401);
  });

  await step('account', async () => {
    await page.click('#next-button');
    await until(async () => (await text()).includes("Let's create an account"));
    await sleep(1000);
    await shot('account');
    const secret = await scanSecret();
    await page.click('#otp-pin input');
    await page.keyboard.type(totp(secret));
    await page.evaluate(() => document.getElementById('validate-otp').click());
    check('account is created', await until(async () => (await text()).includes('Welcome, Admin'), 8000), await text());
  });

  await step('site', async () => {
    fs.mkdirSync('/var/www/first', { recursive: true });
    fs.writeFileSync('/var/www/first/index.php', '<?php echo "php says ", 6 * 7;');
    await page.goto(URL + '/sites', { waitUntil: 'networkidle0' });
    const error = await page.evaluate(async () => {
      const sites = await (await api('list-sites')).json();
      const [version] = await (await api('php-versions')).json();
      sites.push({ site_name: 'First', domains: ['first.test'], path: '/var/www/first', php_version: version });
      return postJSON('write-siteconf', sites).then(() => '', e => e.message);
    });
    check('first site works', error === '' && await until(async () => (await site('first.test', '/')).text.includes('php says 42')), error);
  });

  await browser.close();
  process.exit(result());
})().catch(error => { console.error(error); process.exit(1); });
