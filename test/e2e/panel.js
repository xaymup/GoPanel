// Uses the panel the way a person would, and checks the effect on the system.
const puppeteer = require('puppeteer-core');
const jsQR = require('jsqr');
const { PNG } = require('pngjs');
const crypto = require('crypto');
const fs = require('fs');
const http = require('http');
const https = require('https');
const { execFileSync } = require('child_process');

const URL = 'http://localhost:8888';
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const read = path => fs.readFileSync(path, 'utf8');
let failures = 0;

function check(name, ok, detail) {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${name}${ok || detail === undefined ? '' : ': ' + JSON.stringify(detail)}`);
  if (!ok) failures++;
}

function totp(secret) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  const bits = [...secret].map(c => alphabet.indexOf(c).toString(2).padStart(5, '0')).join('');
  const key = Buffer.from(bits.match(/.{8}/g).map(b => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeUInt32BE(Math.floor(Date.now() / 30000), 4);
  const hash = crypto.createHmac('sha1', key).update(counter).digest();
  const offset = hash[19] & 15;
  return String((hash.readUInt32BE(offset) & 0x7fffffff) % 1e6).padStart(6, '0');
}

function get(url, host) {
  return new Promise((resolve, reject) => {
    const options = { family: 4, headers: host ? { Host: host } : {} };
    // The certificate in this test is self-signed
    if (url.startsWith('https:')) Object.assign(options, { servername: host, rejectUnauthorized: false, agent: false });
    (url.startsWith('https:') ? https : http).get(url, options, res => {
      const chunks = [];
      res.on('data', c => chunks.push(c));
      res.on('end', () => {
        const body = Buffer.concat(chunks);
        resolve({ status: res.statusCode, location: res.headers.location, body, text: body.toString() });
      });
    }).on('error', reject);
  });
}
const site = (host, path) => get('http://127.0.0.1' + path, host);
const secure = (host, path) => get('https://127.0.0.1' + path, host);

async function until(test, ms = 5000) {
  for (const end = Date.now() + ms; Date.now() < end; await sleep(200)) {
    try { const value = await test(); if (value) return value; } catch {}
  }
  return false;
}

(async () => {
  await until(() => get(URL), 10000);
  const browser = await puppeteer.launch({
    executablePath: '/usr/bin/chromium',
    args: ['--no-sandbox', '--disable-dev-shm-usage'],
  });
  const page = await browser.newPage();
  await page.setViewport({ width: 1280, height: 800, deviceScaleFactor: 2 });
  const dialogs = [];
  page.on('dialog', d => { dialogs.push(d.message()); d.accept(); });
  page.on('pageerror', e => check('no script errors', false, e.message));
  page.on('requestfailed', r => r.failure().errorText !== 'net::ERR_ABORTED' &&
    check('requests succeed', false, `${r.url()} ${r.failure().errorText}`));

  const shot = name => page.screenshot({ path: `/out/${name}.png` });
  const open = async path => { await page.goto(URL + path, { waitUntil: 'networkidle0' }); await sleep(500); };
  const text = () => page.evaluate(() => document.body.innerText);
  const fill = async (selector, value) => {
    await page.click(selector, { clickCount: 3 });
    await page.keyboard.press('Backspace');
    await page.type(selector, value);
  };
  const click = label => page.evaluate(label => {
    const el = [...document.querySelectorAll('button, a')].find(e => e.textContent.includes(label) && e.getClientRects().length);
    if (!el) throw new Error('nothing to click: ' + label);
    el.click();
  }, label);
  // Clicks something and returns the message the panel shows for it.
  const act = async run => {
    await page.evaluate(() => { document.getElementById('toasts').innerHTML = ''; });
    await run();
    const message = await until(() => page.$eval('#toasts', e => e.textContent), 8000);
    await sleep(400);
    return message;
  };
  const step = async (name, run) => {
    try { await run(); } catch (error) {
      check(name, false, error.message);
      await shot('failed-' + name.replace(/\W+/g, '-'));
    }
  };
  const login = async secret => {
    await page.click('#otp-pin input');
    await page.keyboard.type(totp(secret));
    await click('Sign in');
    return until(async () => (await text()).includes('Welcome, Admin'), 6000);
  };

  let secret;
  await step('setup', async () => {
    const png = PNG.sync.read((await get(URL + '/api/generate-2fa.png')).body);
    const qr = jsQR(new Uint8ClampedArray(png.data), png.width, png.height);
    secret = new global.URL(qr.data).searchParams.get('secret');
    check('API needs a login', (await get(URL + '/api/list-files?path=/')).status === 401);
    await open('/');
    check('first login with the scanned code', await login(secret));
    check('secret is private', (fs.statSync('/etc/gopanel').mode & 0o777) === 0o600);
    check('secret is not logged', !read('/out/panel.log').includes(secret));
  });

  await step('dashboard', async () => {
    await sleep(6000);
    const spills = await page.$$eval('#loadBar, #diskBar, #memoryBar', bars => bars.filter(bar =>
      bar.getBoundingClientRect().bottom > bar.parentElement.getBoundingClientRect().bottom).map(bar => bar.id));
    check('widgets fit their cards', spills.length === 0, spills);
    check('charts are drawn', (await page.$$('.apexcharts-canvas > svg')).length === 3);
    check('numbers are loaded', /Load average/.test(await text()) && /Used/.test(await text()));
    await shot('dashboard');
  });

  await step('sites', async () => {
    const custom = read('/etc/nginx/sites-enabled/shop');
    await open('/sites');
    await click('Create');
    await sleep(500);
    await fill('#name', 'My blog');
    await fill('#path', '/var/www/blog');
    await fill('#domain', 'blog.test');
    const message = await act(() => click('Save'));
    check('site is saved', message === 'Sites saved', message);
    await shot('sites');
    check('site works', await until(async () => (await site('blog.test', '/')).text.includes('blog home')));
    const php = await site('blog.test', '/info.php');
    check('PHP works', php.text.includes('php says 42'), php);
    check('custom config is untouched', read('/etc/nginx/sites-enabled/shop') === custom);
    check('legacy site is repaired', (await site('legacy.test', '/')).text.includes('shop home'));
    await open('/sites/shop');
    check('custom site is locked', (await text()).includes('custom nginx config'));
  });

  await step('redirects', async () => {
    const add = async (domain, from, to, status) => {
      await page.select('form label:nth-of-type(1) select', domain);
      await fill('form label:nth-of-type(2) input', from);
      await fill('form label:nth-of-type(3) input', to);
      await page.select('form label:nth-of-type(4) select', status);
      return act(() => click('Add'));
    };
    await open('/redirects');
    let message = await add('', '/old-page', '/new-page', '301');
    check('redirect is added', message === 'Redirect added', message);
    message = await add('blog.test', '/shop', 'https://shop.example.com/', '302');
    check('second redirect is added', message === 'Redirect added', message);
    message = await add('', '/bad', 'javascript:alert(1)', '301');
    check('bad redirect is refused', /must be a path/.test(message), message);
    await open('/redirects');
    await shot('redirects');
    let r = await until(async () => { const r = await site('blog.test', '/shop'); return r.status === 302 && r; });
    check('302 for one domain', r && r.location === 'https://shop.example.com/', r);
    r = await site('blog.test', '/old-page');
    check('301 for all domains', r.status === 301 && r.location.endsWith('/new-page'), r);
    check('other pages still work', (await site('blog.test', '/')).status === 200);
    check('one-domain redirect stays on its domain', (await site('legacy.test', '/shop')).status !== 302);

    const before = read('/etc/nginx/gopanel/redirects.conf');
    fs.writeFileSync('/etc/nginx/conf.d/broken.conf', 'nonsense;');
    message = await add('', '/x', '/y', '301');
    fs.unlinkSync('/etc/nginx/conf.d/broken.conf');
    check('rejected config is rolled back', /nginx rejected/.test(message) && read('/etc/nginx/gopanel/redirects.conf') === before, message);
  });

  await step('files', async () => {
    const menu = async (name, item) => {
      await page.evaluate(name => {
        const row = [...document.querySelectorAll('tbody tr')].find(r => r.cells[0].textContent.endsWith(' ' + name));
        if (!row) throw new Error('no file ' + name);
        row.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 700, clientY: 300 }));
      }, name);
      await sleep(400);
      if (item) await click(item);
    };
    await open('/file-manager');
    let message = await act(() => click('Fix Permissions'));
    check('fixing permissions on / is refused', /not part of a website/.test(message), message);
    await fill('#path', '/var/www/blog');
    await page.keyboard.press('Enter');
    await sleep(700);
    await shot('files');
    await menu('index.html');
    await shot('files-menu');
    await click('Edit');
    await page.waitForSelector('#editor');
    await sleep(500);
    await shot('files-editor');
    await page.focus('#editor');
    await page.keyboard.type('edited ');
    message = await act(() => click('Save'));
    check('file is edited', message === 'File saved' && read('/var/www/blog/index.html').includes('edited'), message);
    await menu('index.html', 'Copy');
    message = await act(() => menu('index.html', 'Paste'));
    check('file is copied', fs.existsSync('/var/www/blog/index(1).html'), message);
    message = await act(() => menu('index(1).html', 'Compress'));
    check('file is compressed', fs.existsSync('/var/www/blog/index(1).html.zip'), message);
    message = await act(() => menu('index(1).html.zip', 'Extract'));
    check('archive is extracted', fs.readdirSync('/var/www/blog').some(f => fs.statSync('/var/www/blog/' + f).isDirectory()), message);
    dialogs.length = 0;
    message = await act(() => menu('index(1).html.zip', 'Delete'));
    check('file is deleted after confirming', dialogs.length === 1 && !fs.existsSync('/var/www/blog/index(1).html.zip'), message);
    const input = await page.$('input[type=file]');
    fs.writeFileSync('/tmp/upload.txt', 'uploaded');
    message = await act(() => input.uploadFile('/tmp/upload.txt'));
    check('file is uploaded', message === 'Uploaded' && read('/var/www/blog/upload.txt') === 'uploaded', message);
    message = await act(() => click('Fix Permissions'));
    check('site permissions are fixed', message === 'Permissions fixed' && fs.statSync('/var/www/blog/index.html').uid === 33, message);
  });

  await step('services', async () => {
    const systemctl = (...args) => { try { return execFileSync('systemctl', args).toString().trim(); } catch (e) { return String(e.stdout).trim(); } };
    const pid = unit => systemctl('show', '--property=MainPID', '--value', unit);
    const rows = () => page.$$eval('tbody tr', rows => rows.map(r => r.innerText.replace(/\s+/g, ' ')));
    const press = name => act(() => page.evaluate(name => {
      [...document.querySelectorAll('tbody tr')].find(r => r.cells[0].textContent === name).querySelector('button').click();
    }, name));
    await open('/server');
    const all = await rows();
    check('services are running', all.length === 4 && all.every(r => r.includes('Running')), all);
    await shot('server');

    let before = pid('nginx');
    let message = await press('Nginx');
    check('nginx is restarted', message === 'Nginx restarted' && pid('nginx') !== before, message);
    check('sites still work', await until(async () => (await site('blog.test', '/')).status === 200));

    before = pid('nginx');
    fs.writeFileSync('/etc/nginx/conf.d/broken.conf', 'nonsense;');
    message = await press('Nginx');
    fs.unlinkSync('/etc/nginx/conf.d/broken.conf');
    check('broken config prevents a restart', /config has an error/.test(message) && pid('nginx') === before, message);

    before = pid('php8.2-fpm');
    message = await press('PHP 8.2');
    check('PHP is restarted', message === 'PHP 8.2 restarted' && pid('php8.2-fpm') !== before, message);

    systemctl('stop', 'cron');
    await click('Refresh');
    check('stopped service is shown', await until(async () => (await rows()).some(r => /^Cron.*Stopped/.test(r))), await rows());
    message = await press('Cron');
    check('stopped service is started', message === 'Cron started' && systemctl('is-active', 'cron') === 'active', message);
  });

  await step('logs', async () => {
    await open('/logs');
    await page.select('select', '/var/log/nginx/My_blog_access.log');
    check('log is shown', await until(async () => (await page.$eval('pre', e => e.textContent)).includes('GET /')));
    await page.click('input[type=checkbox]');
    await site('blog.test', '/follow-me');
    check('log is followed', await until(async () => (await page.$eval('pre', e => e.textContent)).includes('/follow-me'), 9000));
    await shot('logs');
    await page.type('input[placeholder="404"]', 'follow-me');
    await sleep(300);
    const lines = (await page.$eval('pre', e => e.textContent)).split('\n');
    check('log is filtered', lines.every(l => l.includes('follow-me')), lines);
  });

  await step('crons', async () => {
    const command = 'input[maxlength="900"]';
    await open('/crons');
    await page.select('select', '* * * * *');
    await fill(command, 'date +%F > /tmp/cron-ran');
    let message = await act(() => click('Add'));
    check('cron job is added', message === 'Cron job added', message);
    await page.select('select', '@daily');
    await fill(command, 'php /var/www/blog/cleanup.php');
    message = await act(() => click('Add'));
    check('second cron job is added', message === 'Cron job added', message);
    message = await act(() => page.evaluate(() => document.querySelectorAll('tbody input')[1].click()));
    check('cron job is turned off', /^#disabled @daily www-data php/m.test(read('/etc/cron.d/gopanel')), message);
    check('checkbox shows it', !(await page.$$eval('tbody input', e => e[1].checked)));
    await page.select('select', '');
    await sleep(200);
    await fill('input[placeholder="0 3 * * 1-5"]', '99 * * * *');
    await fill(command, 'true');
    message = await act(() => click('Add'));
    check('bad schedule is refused', /not a valid minute/.test(message), message);
    await open('/crons');
    await shot('crons');
    check('cron runs the job', await until(() => /^\d{4}-\d\d-\d\d\n$/.test(read('/tmp/cron-ran')), 130000));
    message = await act(() => click('Delete'));
    check('cron job is deleted', !read('/etc/cron.d/gopanel').includes('cron-ran'), message);
  });

  await step('certbot', async () => {
    const conf = '/etc/nginx/sites-enabled/My_blog';
    execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '30', '-subj', '/CN=blog.test',
      '-addext', 'subjectAltName=DNS:blog.test', '-keyout', '/etc/ssl/blog.key', '-out', '/etc/ssl/blog.crt'], { stdio: 'pipe' });
    // The real certbot edits the site the panel made; only the certificate is our own
    execFileSync('certbot', ['install', '--nginx', '--non-interactive', '-d', 'blog.test', '--redirect',
      '--cert-path', '/etc/ssl/blog.crt', '--fullchain-path', '/etc/ssl/blog.crt', '--key-path', '/etc/ssl/blog.key'], { stdio: 'pipe' });
    const certbotConf = read(conf);
    fs.writeFileSync('/out/certbot-site.conf', certbotConf);
    const works = async () => {
      const [home, php, plain] = [await secure('blog.test', '/'), await secure('blog.test', '/info.php'), await site('blog.test', '/')];
      return home.text.includes('blog home') && php.text.includes('php says 42') &&
        plain.status === 301 && plain.location === 'https://blog.test/';
    };
    const untouched = async () => read(conf) === certbotConf && await works();
    check('certbot changed the site', certbotConf.includes('managed by Certbot') && certbotConf.includes('ssl_certificate'));
    check('HTTPS works', await until(works));

    await open('/sites/My_blog');
    const sites = await page.evaluate(async () => (await api('list-sites')).json());
    const blog = sites.find(s => s.site_name === 'My blog');
    check('certbot site is read correctly', blog && !blog.managed && blog.https && blog.redirects && blog.domains.join() === 'blog.test' &&
      blog.path === '/var/www/blog' && blog.php_version === '8.2', blog);
    check('certbot site is explained', (await text()).includes('Certbot added HTTPS'));

    // A second PHP version, which is really the first one
    fs.symlinkSync('/run/php/php8.2-fpm.sock', '/run/php/php8.3-fpm.sock');
    await open('/sites/My_blog');
    await click('Edit');
    await sleep(300);
    check('name and domains are locked', await page.$eval('#name', e => e.disabled) && await page.$eval('#domain', e => e.hidden));
    await fill('#path', '/var/www/shop');
    await page.select('select', '8.3');
    await shot('sites-certbot');
    let message = await act(() => click('Save'));
    const edited = certbotConf.replace('root /var/www/blog;', 'root /var/www/shop;').replace('php8.2-fpm.sock', 'php8.3-fpm.sock');
    check('root and PHP version are changed in place', message === 'Sites saved' && read(conf) === edited && edited !== certbotConf, message);
    check('HTTPS serves the new root', await until(async () => (await secure('blog.test', '/')).text.includes('shop home')));
    await click('Edit');
    await sleep(300);
    await fill('#path', '/var/www/blog');
    message = await act(() => click('Save'));
    check('HTTPS works with the other PHP version', message === 'Sites saved' && await until(works), message);
    fs.writeFileSync('/etc/nginx/conf.d/broken.conf', 'nonsense;');
    await click('Edit');
    await sleep(300);
    await page.select('select', '8.2');
    message = await act(() => click('Save'));
    check('rejected edit is rolled back', /nginx rejected/.test(message) && read(conf).includes('php8.3-fpm.sock'), message);
    fs.unlinkSync('/etc/nginx/conf.d/broken.conf');
    message = await act(() => click('Save'));
    check('changing it back restores the file exactly', message === 'Sites saved' && await until(untouched), message);

    // Returns the panel's error, or '' if it accepted the list
    const save = list => page.evaluate(list => postJSON('write-siteconf', list).then(() => '', e => e.message), list);
    let error = await save(sites.map(s => s === blog ? { ...s, domains: ['other.test'] } : s));
    check('changing its domains is refused', /tied to its domains/.test(error) && await untouched(), error);
    error = await save(sites.filter(s => s !== blog));
    check('deleting it is refused', /custom nginx config/.test(error) && await untouched(), error);

    error = await save([...sites, { site_name: 'Second', domains: ['second.test'], path: '/var/www/shop', php_version: '8.2', managed: true }]);
    check('another site can be added', error === '' && await until(async () => (await site('second.test', '/')).text.includes('shop home')), error);
    check('certbot site is untouched by that', await untouched());

    await open('/redirects');
    const list = await page.evaluate(async () => (await api('list-redirects')).json());
    error = await page.evaluate(list => postJSON('write-redirects', list).then(() => '', e => e.message),
      [...list, { domain: 'blog.test', from: '/after-certbot', to: '/info.php', status: 302 }]);
    const r = await until(async () => { const r = await secure('blog.test', '/after-certbot'); return r.status === 302 && r; });
    check('redirects work over HTTPS', error === '' && r && r.location === 'https://blog.test/info.php', r || error);
    check('certbot site is untouched by redirects', await untouched());

    await open('/server');
    message = await act(() => page.evaluate(() => document.querySelector('tbody button').click()));
    check('HTTPS survives an nginx restart', message === 'Nginx restarted' && await until(untouched), message);
  });

  await step('logout', async () => {
    await click('Logout');
    check('logout works', await until(async () => (await text()).includes('Enter the OTP Code')));
    await shot('login');
    check('second login works', await login(secret));
  });

  await browser.close();
  console.log(failures ? `${failures} check(s) failed` : 'All checks passed');
  process.exit(failures ? 1 : 0);
})().catch(error => { console.error(error); process.exit(1); });
