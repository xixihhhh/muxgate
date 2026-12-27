const test = require('node:test');
const assert = require('node:assert/strict');
const { realpathSync, mkdtempSync, writeFileSync, readFileSync, rmSync, symlinkSync } = require('node:fs');
const { spawnSync } = require('node:child_process');
const { tmpdir } = require('node:os');
const { resolve, join } = require('node:path');

test('checks fixed point totals and refuses empty, invalid and linked files', t => {
  const root = realpathSync(mkdtempSync(join(tmpdir(),'ledger-action-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const file = join(root,'ledger.json');
  const output = join(root,'output'), summary = join(root,'summary');
  function run(limit, input='ledger.json') {
    writeFileSync(output, '');
    const result = spawnSync(process.execPath, ['--permission','--allow-fs-read='+__dirname,
      '--allow-fs-read='+root,'--allow-fs-write='+output,'--allow-fs-write='+summary,
      '--disallow-code-generation-from-strings','--disable-proto=throw',resolve(__dirname,'check.cjs')],
      {env:{GITHUB_WORKSPACE:root, GITHUB_OUTPUT:output, GITHUB_STEP_SUMMARY:summary,
        LEDGER_INPUT:input, LEDGER_LIMIT:limit}});
    assert.equal(result.stderr.toString(),'');
    return readFileSync(output,'utf8').trim();
  }
  const save = rows => writeFileSync(file, JSON.stringify({object:'list',timezone:'UTC',currency:'USD',total:rows.length,data:rows}));
  const row = {job_id:'private\n::warning::',cost_usd:0.1};
  save([row,{job_id:'two',cost_usd:0.2}]);
  assert.equal(run('0.30'),'status=pass');
  assert.equal(run('0.2999'),'status=fail');
  assert.equal(run('-1'),'status=error');
  assert.equal(run('1','../file'),'status=error');
  symlinkSync(file,join(root,'linked'));
  assert.equal(run('1','linked'),'status=error');
  save([]);
  assert.equal(run('1'),'status=unverified');
  save([row,row]);
  assert.equal(run('1'),'status=error');
  assert.doesNotMatch(readFileSync(summary,'utf8'),/private|warning/);
});
