// Shared by the browser tests.
const jsQR = require('jsqr');
const { PNG } = require('pngjs');
const crypto = require('crypto');
const fs = require('fs');
const http = require('http');
const https = require('https');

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

function result() {
  console.log(failures ? `${failures} check(s) failed` : 'All checks passed');
  return failures ? 1 : 0;
}

// Reads the secret from the QR code the panel shows during setup.
async function scanSecret() {
  const png = PNG.sync.read((await get(URL + '/api/generate-2fa.png')).body);
  const qr = jsQR(new Uint8ClampedArray(png.data), png.width, png.height);
  return new global.URL(qr.data).searchParams.get('secret');
}

module.exports = { URL, sleep, read, check, result, scanSecret, totp, get, site, secure, until };
