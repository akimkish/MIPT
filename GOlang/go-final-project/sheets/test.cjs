const assert = require('node:assert/strict');
const vm = require('node:vm');
const fs = require('node:fs');
let name = 'Бюджеты', token = 'fixture', status = 200, result, id;
const calls = [];
const sheet = {
  getName: () => name, getActiveCell: () => ({getRow: () => 2}), getLastRow: () => 6,
  getRange: (...args) => ({
    getValues: () => [name === 'Бюджеты' ? ['food', 200] : [150, 'food', 'abc', '2025-09-10', '']],
    getCell: (r,c) => ({setValue: v => {assert.deepEqual([r,c],[1,5]); id = v;}}),
    getDisplayValues: () => [['2025-09-10','2025-09-11']],
    setValues: v => {assert.deepEqual(args,[3,1,4,3]); result = JSON.parse(JSON.stringify(v));}
  })
};
const context = {
  SpreadsheetApp: {getActiveSheet: () => sheet, getActive: () => ({getSheetByName: () => sheet})},
  PropertiesService: {getScriptProperties: () => ({getProperty: () => 'https://gateway.invalid'}),
    getUserProperties: () => ({getProperty: () => token, deleteProperty: () => {token = null;}})},
  UrlFetchApp: {fetch(url, opts) {
    assert.equal(opts.followRedirects,false);
    assert.equal(opts.headers.Authorization,'Bearer fixture');
    calls.push([url,opts.payload && JSON.parse(opts.payload)]);
    return {getResponseCode: () => status, getContentText: () => JSON.stringify({id: 19, totals: {food:150,'=x':20}, percentages:{food:75}, total:170})};
  }}
};
vm.runInNewContext(fs.readFileSync(__dirname + '/Code.gs','utf8'),context);
context.sendBudget(); name = 'Расходы'; context.sendExpense(); context.loadReport();
assert.deepEqual(calls[0],['https://gateway.invalid/api/budgets',{category:'food',limit:200}]);
assert.deepEqual(calls[1][1],{amount:150,category:'food',description:'abc',date:'2025-09-10'});
assert.equal(id,19);
assert.deepEqual(result,[["'=x",20,''],['food',150,75],['Итого',170,''],['','','']]);
status = 401; id = null; assert.throws(() => context.sendExpense(),/401/);
assert.equal(id,null); assert.equal(token,null);
