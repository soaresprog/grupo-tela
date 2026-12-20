// Teste das novidades da 3.1 (Linux, sem janela): duas instâncias numa aba
// invisível do Brave (tela falsa), sala na rede local.
//  - tela cheia de uma tela recebida: entra, troca o botão, sai (Esc/botão)
//  - ocultar a tela de alguém (só para mim), ocultar todas as telas da pessoa,
//    mostrar de novo; ocultar a minha tela para a sala (os outros veem o aviso)
//  - configurações: lista de métodos de captura, salvar, "Reabrir agora"
//  - aviso de versão nova (latest.json de teste)
// Uso: node e2e-novidades.mjs <cdp> <url-ana> <url-beto> <pasta-prints>
import { chromium } from 'playwright-core';

const [CDP, URL_ANA, URL_BETO, PRINTS] = process.argv.slice(2);
let falhas = 0;
const ok = (c, m) => { console.log((c ? '  ✔ ' : '  ✘ ') + m); if (!c) falhas++; };
const browser = await chromium.connectOverCDP(`http://127.0.0.1:${CDP}`);
const ctx = browser.contexts()[0] || await browser.newContext();
async function abrir(url, quem) {
  const pg = await ctx.newPage();
  await pg.setViewportSize({ width: 1280, height: 800 });
  pg.on('pageerror', (e) => { console.log(`  [${quem}] erro JS: ${e.message}`); falhas++; });
  pg.on('dialog', (d) => d.accept());
  await pg.goto(url);
  await pg.waitForSelector('#btn-criar');
  return pg;
}
const ana = await abrir(URL_ANA, 'Ana');
const beto = await abrir(URL_BETO, 'Beto');

console.log('1) Aviso de versão nova');
await ana.waitForSelector('#aviso-atualizacao:not([hidden])', { timeout: 15000 }).catch(() => {});
ok(await ana.isVisible('#aviso-atualizacao'), 'aviso aparece: ' + (await ana.textContent('#aa-titulo')));
ok(await ana.isVisible('#aa-atualizar'), 'botão "Atualizar agora" visível');
if (PRINTS) await ana.screenshot({ path: `${PRINTS}/aviso-atualizacao.png` });
await ana.click('#aa-depois');
ok(!(await ana.isVisible('#aviso-atualizacao')), '"Depois" esconde o aviso');

console.log('2) Configurações: método de captura');
await ana.click('#inicio .btn-config');
await ana.waitForSelector('#dlg-config[open]');
await ana.waitForFunction(() => document.querySelectorAll('#cfg-captura option').length >= 2, null, { timeout: 5000 }).catch(() => {});
const metodos = await ana.$$eval('#cfg-captura option', (os) => os.map((o) => o.value));
ok(metodos.includes('auto') && metodos.length >= 3, 'métodos: ' + metodos.join(', '));
ok((await ana.textContent('#cfg-versao')).includes('9.9.9'), 'versão nova aparece nas configurações: ' + (await ana.textContent('#cfg-versao')));
await ana.selectOption('#cfg-captura', 'x11');
await ana.waitForSelector('#cfg-reabrir:not([hidden])', { timeout: 5000 }).catch(() => {});
ok(await ana.isVisible('#cfg-reabrir'), 'trocar o método mostra "Reabrir agora"');
if (PRINTS) await ana.screenshot({ path: `${PRINTS}/configuracoes.png` });
const salvo = await ana.evaluate(async () => (await (await fetch('/api/config', { headers: { 'X-GT-Token': sessionStorage.getItem('gt-token') } })).json()).captura);
ok(salvo === 'x11', 'método salvo no programa (config.json): ' + salvo);
await ana.selectOption('#cfg-captura', 'auto');
await ana.waitForFunction(() => document.querySelector('#cfg-reabrir').hidden, null, { timeout: 5000 }).catch(() => {});
ok(!(await ana.isVisible('#cfg-reabrir')), 'voltar ao método em uso esconde o "Reabrir agora"');
await ana.click('#form-config button[value=fechar]');

console.log('3) Sala com duas telas da Ana');
await ana.fill('#nome', 'Ana'); await beto.fill('#nome', 'Beto');
await ana.click('#hospedagem button:has-text("Só rede local")');
await ana.waitForSelector('#hospedagem .ponto.ligado', { timeout: 8000 });
await ana.click('#btn-criar');
await ana.waitForSelector('#sala:not([hidden])');
const codigo = (await ana.textContent('#sala-codigo')).trim();
await beto.fill('#codigo', codigo); await beto.click('#btn-entrar');
await beto.waitForFunction(() => document.querySelectorAll('#pessoas li').length === 2, null, { timeout: 10000 });
for (let i = 1; i <= 2; i++) {
  await ana.click('#btn-compartilhar');
  await ana.waitForSelector('#dlg-tela[open]');
  await ana.selectOption('#som-tela', '');
  await ana.selectOption('#qualidade', '720p30');
  await ana.click('#form-tela button[value=ok]');
  await ana.waitForFunction((n) => window.__gt.envios.size === n, i, { timeout: 10000 });
}
const n = await beto.waitForFunction(() => {
  const vs = [...document.querySelectorAll('#telas .tile video')].filter((v) => v.videoWidth > 0);
  return vs.length >= 2 && vs.length;
}, null, { timeout: 25000 }).then((h) => h.jsonValue()).catch(() => 0);
ok(n === 2, `Beto recebe 2 telas (${n})`);

console.log('4) Tela cheia');
const t1 = '#telas .tile:nth-of-type(2)';
await beto.hover(t1);
await beto.click(`${t1} .b-cheia`);
await beto.waitForFunction(() => !!document.fullscreenElement, null, { timeout: 5000 }).catch(() => {});
ok(await beto.evaluate((s) => document.fullscreenElement === document.querySelector(s), t1), 'a tela clicada entra em tela cheia');
ok(await beto.evaluate((s) => document.querySelector(s + ' .b-cheia').title.startsWith('Sair'), t1), 'botão vira "Sair da tela cheia"');
ok(await beto.evaluate(() => document.fullscreenElement.contains(document.getElementById('toast'))), 'avisos (toast) aparecem dentro da tela cheia');
if (PRINTS) await beto.screenshot({ path: `${PRINTS}/tela-cheia.png` });
const t2 = '#telas .tile:nth-of-type(3)';
await beto.evaluate((s) => document.querySelector(s + ' .b-cheia').click(), t2);
await beto.waitForFunction((s) => document.fullscreenElement === document.querySelector(s), t2, { timeout: 5000 }).catch(() => {});
ok(await beto.evaluate((s) => document.fullscreenElement === document.querySelector(s), t2), 'clicar na tela cheia de outra tela troca direto (sem sair antes)');
await beto.keyboard.press('Escape');
await beto.waitForFunction(() => !document.fullscreenElement, null, { timeout: 5000 }).catch(() => {});
ok(await beto.evaluate(() => !document.fullscreenElement), 'Esc sai da tela cheia');
ok(await beto.evaluate((s) => document.querySelector(s + ' .b-cheia').title === 'Tela cheia', t2), 'botão volta a "Tela cheia"');
await beto.dblclick(`${t1} video`);
await beto.waitForFunction(() => !!document.fullscreenElement, null, { timeout: 5000 }).catch(() => {});
ok(await beto.evaluate(() => !!document.fullscreenElement), 'clique duplo entra');
await beto.dblclick(`${t1} video`);
await beto.waitForFunction(() => !document.fullscreenElement, null, { timeout: 5000 }).catch(() => {});
ok(await beto.evaluate(() => !document.fullscreenElement), 'clique duplo de novo sai');

console.log('5) Ocultar a tela de alguém (só para mim)');
await beto.hover(t1);
await beto.click(`${t1} .b-ocultar`);
ok(await beto.evaluate(() => document.querySelectorAll('#telas .tile.oculta').length === 1), 'a tela some da grade');
ok(await beto.isVisible('#ocultas'), 'faixa "Ocultas para você" aparece: ' + (await beto.textContent('#lista-ocultas')));
ok(await beto.evaluate(() => document.querySelector('#telas .tile.oculta video').muted), 'o som da tela oculta fica mudo');
ok(await ana.evaluate(() => [...window.__gt.envios.values()].every((e) => !e.oculta)), 'para a Ana nada mudou');
await beto.click('#lista-ocultas button');
ok(await beto.evaluate(() => !document.querySelector('#telas .tile.oculta')) && !(await beto.isVisible('#ocultas')), '"Mostrar" traz a tela de volta');
await beto.click('#pessoas .b-ocultar-pessoa');
ok(await beto.evaluate(() => document.querySelectorAll('#telas .tile.oculta').length === 2), 'ocultar a pessoa esconde as 2 telas dela');
ok(await beto.isVisible('#vazio') && (await beto.textContent('#vazio-titulo')).includes('ocultas'), 'aviso "Todas as telas estão ocultas"');
if (PRINTS) await beto.screenshot({ path: `${PRINTS}/ocultas.png` });
await beto.click('#pessoas .b-ocultar-pessoa');
ok(await beto.evaluate(() => !document.querySelector('#telas .tile.oculta')), 'mostrar a pessoa de novo traz as 2');
ok((await beto.locator('#pessoas li').count()) === 2, 'Beto continua na sala');

console.log('6) Ana oculta a própria tela para a sala (sem parar)');
await ana.click('#meus li:first-child .b-ocultar-meu');
await beto.waitForSelector('#telas .tile.pausada', { timeout: 8000 }).catch(() => {});
ok(await beto.isVisible('#telas .tile.pausada .capa-oculta'), 'Beto vê "' + ((await beto.textContent('#telas .tile.pausada .capa-rot').catch(() => '')) || '?') + '"');
ok(await ana.evaluate(() => window.__gt.envios.size === 2), 'a Ana continua enviando as 2 (nada parou)');
const semImagem = await ana.evaluate(() => [...window.__gt.pares.values()].every((p) => [...p.senders.values()][0].filter((s) => s.gnVideo).every((s) => s.track === null)));
ok(semImagem, 'a imagem deixou de ir (replaceTrack(null))');
if (PRINTS) { await ana.screenshot({ path: `${PRINTS}/minha-oculta.png` }); await beto.screenshot({ path: `${PRINTS}/amigo-ocultou.png` }); }
await ana.click('#meus li:first-child .b-ocultar-meu');
await beto.waitForFunction(() => !document.querySelector('#telas .tile.pausada'), null, { timeout: 8000 }).catch(() => {});
ok(await beto.evaluate(() => !document.querySelector('#telas .tile.pausada')), 'mostrar de novo: o aviso some para o Beto');

await browser.close();
console.log(falhas ? `\n${falhas} FALHA(S)` : '\nTudo certo.');
process.exit(falhas ? 1 : 0);
