function onOpen() {
  SpreadsheetApp.getUi().createMenu('Ledger')
    .addItem('Указать временный токен', 'setAccessToken')
    .addItem('Задать лимит', 'sendBudget')
    .addItem('Записать расход', 'sendExpense')
    .addItem('Получить отчёт', 'loadReport').addToUi();
}

function setAccessToken() {
  const ui = SpreadsheetApp.getUi();
  const result = ui.prompt('Вставьте временный JWT без Bearer', ui.ButtonSet.OK_CANCEL);
  if (result.getSelectedButton() === ui.Button.OK) {
    PropertiesService.getUserProperties().setProperty('TOKEN', result.getResponseText().trim());
  }
}

function request_(path, data) {
  const origin = PropertiesService.getScriptProperties().getProperty('GATEWAY_ORIGIN');
  const user = PropertiesService.getUserProperties();
  const token = user.getProperty('TOKEN');
  if (!token || !/^https:\/\/[a-z0-9.-]+$/i.test(origin)) throw Error('Проверьте HTTPS-адрес и токен');
  const options = {headers: {Authorization: 'Bearer ' + token}, followRedirects: false, muteHttpExceptions: true};
  if (data) Object.assign(options, {method: 'post', contentType: 'application/json', payload: JSON.stringify(data)});
  const response = UrlFetchApp.fetch(origin + '/api/' + path, options);
  const status = response.getResponseCode();
  if (status === 401) user.deleteProperty('TOKEN');
  if (status !== 200 && status !== 201) throw Error('Gateway HTTP ' + status);
  return JSON.parse(response.getContentText());
}

function selected_(name) {
  const sheet = SpreadsheetApp.getActiveSheet();
  const row = sheet.getActiveCell().getRow();
  if (sheet.getName() !== name || row < 2) throw Error('Выберите строку данных на листе ' + name);
  return sheet.getRange(row, 1, 1, name === 'Расходы' ? 5 : 2);
}

function sendBudget() {
  const [category, limit] = selected_('Бюджеты').getValues()[0];
  request_('budgets', {category, limit});
}

function sendExpense() {
  const range = selected_('Расходы');
  const [amount, category, description, date, id] = range.getValues()[0];
  if (id !== '' || typeof date !== 'string') throw Error('Нужны пустой ID и текстовая дата YYYY-MM-DD');
  const saved = request_('transactions', {amount, category, description, date});
  range.getCell(1, 5).setValue(saved.id);
}

function loadReport() {
  const sheet = SpreadsheetApp.getActive().getSheetByName('Отчёт');
  const [from, to] = sheet.getRange('A1:B1').getDisplayValues()[0];
  const data = request_('reports/summary?details=true&from=' + encodeURIComponent(from) + '&to=' + encodeURIComponent(to));
  if (!Number.isSafeInteger(data.total)) throw Error('Сумма вне точного диапазона Sheets');
  const rows = Object.keys(data.totals).sort().map(name => [
    // Не позволяем таблице трактовать название категории как формулу.
    /^[=+@'\-]/.test(name) ? "'" + name : name, data.totals[name],
    Object.prototype.hasOwnProperty.call(data.percentages, name) ? data.percentages[name] : ''
  ]);
  rows.push(['Итого', data.total, '']);
  const count = Math.max(rows.length, sheet.getLastRow() - 2);
  while (rows.length < count) rows.push(['', '', '']);
  sheet.getRange(3, 1, count, 3).setValues(rows);
}
