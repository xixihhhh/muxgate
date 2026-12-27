// Only the status and aggregate amounts are reported. No subprocess or network is needed.
const { appendFileSync, lstatSync, readFileSync, realpathSync } = require('node:fs');
const { isAbsolute, join } = require('node:path');

function price(value) {
  const match = /^(\d{1,12})(?:\.(\d{1,4}))?$/.exec(value);
  if (!match) throw new Error();
  return BigInt(match[1]) * 10000n + BigInt((match[2] || '').padEnd(4, '0'));
}
function check() {
  const path = process.env.LEDGER_INPUT;
  const cap = price(process.env.LEDGER_LIMIT);
  if (!path || isAbsolute(path) || /[:\\\0]/.test(path)) throw new Error();
  let file = realpathSync(process.env.GITHUB_WORKSPACE);
  for (const part of path.split('/')) {
    if (!part || part === '.' || part === '..') throw new Error();
    file = join(file, part);
    if (lstatSync(file).isSymbolicLink()) throw new Error();
  }
  const info = lstatSync(file);
  if (!info.isFile() || info.size > 16 * 1024 * 1024) throw new Error();
  const ledger = JSON.parse(readFileSync(file, 'utf8'));
  if (ledger.object !== 'list' || ledger.currency !== 'USD' || ledger.timezone !== 'UTC' ||
      !Array.isArray(ledger.data) || ledger.data.length !== ledger.total) throw new Error();
  const seen = new Set();
  let spent = 0n;
  for (const row of ledger.data) {
    if (!Number.isFinite(row.cost_usd) || typeof row.job_id !== 'string' ||
        !row.job_id.trim() || seen.has(row.job_id)) throw new Error();
    seen.add(row.job_id);
    spent += price(String(row.cost_usd));
  }
  const status = !seen.size ? 'unverified' : spent > cap ? 'fail' : 'pass';
  const usd = (spent / 10000n) + '.' + String(spent % 10000n).padStart(4, '0');
  return { status, message: seen.size + ' entries · USD ' + usd };
}

let result;
try { result = check(); }
catch { result = { status: 'error', message: 'Check the ledger and USD limit locally.' }; }
appendFileSync(process.env.GITHUB_OUTPUT, 'status=' + result.status + '\n');
appendFileSync(process.env.GITHUB_STEP_SUMMARY, '### MuxGate · ' + result.status + '\n\n' + result.message + '\n');
process.exitCode = {pass: 0, fail: 1, unverified: 2, error: 3}[result.status];
