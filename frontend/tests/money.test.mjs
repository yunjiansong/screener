import assert from 'node:assert/strict';
import { test } from 'node:test';
import { compact, money } from '../src/api.ts';

test('Chinese units retain currency and meaningful precision', () => {
  assert.equal(money(12e9), '120亿美元');
  assert.equal(money(12e6), '1200万美元');
  assert.equal(money(1.2612405e9), '12.61亿美元');
  assert.equal(money(12e9, 'CNY', 7.2), '120亿人民币');
  assert.equal(money(12e6, 'RMB'), '1200万人民币');
  assert.equal(money(1e12), '1万亿美元');
  assert.equal(money(-12e6), '-1200万美元');
  assert.equal(money(0), '0美元');
  assert.equal(money(123.45), '123.45美元');
  assert.equal(money(99999999), '1亿美元');
});

test('other currencies convert only with a valid units-per-USD rate', () => {
  assert.equal(money(12e9, 'JPY', 150), '约8000万美元');
  assert.equal(money(12e6, 'HKD', 8), '约150万美元');
  assert.equal(money(12e6, 'HKD'), '1200万港元');
  for (const fx of [0, -1, NaN, Infinity]) {
    assert.equal(money(12e6, 'EUR', fx), '1200万欧元');
  }
  assert.equal(money(12e6, 'XYZ'), '1200万XYZ');
  assert.equal(money(12e6, ''), '1200万（币种未知）');
  for (const v of [null, undefined, NaN, Infinity, -Infinity]) assert.equal(money(v), '—');
});

test('non-monetary volumes use Chinese units without currency', () => {
  assert.equal(compact(12e6), '1200万');
  assert.equal(compact(12e9), '120亿');
  assert.equal(compact(0), '0');
});
