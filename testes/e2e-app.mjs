// Teste ponta a ponta do programa (Linux): duas instâncias do Go Nate.
//  · Ana  = janela Qt de verdade (go-nate + go-nate-janela), controlada por CDP
//  · Beto = outra instância (-sem-janela) com a interface num Brave headless
// Abre as salas em modo "rede local" (o túnel da Cloudflare não é aberto no teste)
// e captura de tela falsa (flags --use-fake-*), para rodar sem clicar em nada.
// Uso: node e2e-app.mjs <cdp-qt> <cdp-brave> <url-beto>
import { chromium } from 'playwright-core';
import { paginaCDP } from './cdp.mjs';

const [CDP_QT, CDP_BRAVE, URL_BETO] = process.argv.slice(2);
let falhas = 0;
const ok = (c, m) => { console.log((c ? '  ✔ ' : '  ✘ ') + m); if (!c) falhas++; };
const J = JSON.stringify;

const ana = await paginaCDP(CDP_QT, (t) => t.url.includes('127.0.0.1'));
await ana.esperar(`document.readyState === 'complete' && !!document.querySelector('#btn-criar')`);

console.log('1) Ana (janela Qt) abre as salas na rede local e cria uma sala rápida');
await ana.avaliar(`window.confirm = () => true; document.querySelector('#nome').value = 'Ana'; document.querySelector('#nome').dispatchEvent(new Event('input')); [...document.querySelectorAll('#hospedagem button')].find((b) => b.textContent.includes('rede local')).click(); 1`);
await ana.esperar(`!!document.querySelector('#hospedagem .ponto.ligado')`, 10000);
await ana.avaliar(`document.querySelector('#btn-criar').click(); 1`);
const codigo = await ana.esperar(`!document.querySelector('#sala').hidden && /-/.test(document.querySelector('#sala-codigo').textContent) && document.querySelector('#sala-codigo').textContent`);
ok(/^[\d.]+:\d+-[A-Z0-9]{6}$/.test(codigo || ''), `sala criada, código ${codigo}`);
ok(await ana.avaliar(`!!navigator.mediaDevices.getDisplayMedia`), 'janela Qt pode capturar a tela (getDisplayMedia)');
ok(await ana.avaliar(`document.fonts.check('14px Inter')`), 'fonte Inter (do catálogo) carregada na janela Qt');

console.log('2) Beto entra com o código (e um código errado falha)');
const browser = await chromium.connectOverCDP(`http://127.0.0.1:${CDP_BRAVE}`);
const ctx = browser.contexts()[0] || await browser.newContext();
const beto = await ctx.newPage();
beto.on('pageerror', (e) => console.log('[Beto] erro JS:', e.message));
await beto.goto(URL_BETO);
beto.on('dialog', (d) => d.accept());
await beto.fill('#nome', 'Beto');
await beto.fill('#codigo', 'sem-senha-x');
await beto.click('#btn-entrar');
ok((await beto.textContent('#aviso-inicio')).includes('inválido'), 'código mal formatado é recusado');
await beto.fill('#codigo', codigo);
await beto.click('#btn-entrar');
await beto.waitForFunction(() => document.querySelectorAll('#pessoas li').length === 2, null, { timeout: 8000 }).catch(() => {});
ok((await beto.locator('#pessoas li').count()) === 2, 'Beto vê 2 pessoas na sala');
ok(await ana.esperar(`document.querySelectorAll('#pessoas li').length === 2`, 8000), 'Ana vê o Beto');

console.log('3) Ana compartilha a tela → Beto recebe');
await ana.avaliar(`document.querySelector('#btn-compartilhar').click(); 1`);
await ana.esperar(`document.querySelector('#dlg-tela').open`, 8000);
await ana.avaliar(`document.querySelector('#qualidade').value='720p30'; document.querySelector('#som-tela').value=''; document.querySelector('#form-tela button[value=ok]').click(); 1`);
const r1 = await beto.waitForFunction(() => {
  const v = document.querySelector('#telas .tile video');
  return v && v.videoWidth > 0 && v.currentTime > 0 && `${v.videoWidth}x${v.videoHeight}`;
}, null, { timeout: 20000 }).then((h) => h.jsonValue()).catch(() => null);
ok(!!r1, `Beto recebe o vídeo da Ana (${r1})`);

console.log('4) Beto compartilha → Ana (Qt) recebe');
await beto.click('#btn-compartilhar');
await beto.selectOption('#som-tela', '');
await beto.click('#form-tela button[value=ok]');
const r2 = await ana.esperar(`(() => { for (const v of document.querySelectorAll('#telas .tile video')) if (v.videoWidth > 0 && v.currentTime > 0) return v.videoWidth + 'x' + v.videoHeight; })()`, 20000);
ok(!!r2, `Ana recebe o vídeo do Beto (${r2})`);
await beto.waitForTimeout(3000);
const codec = await beto.evaluate(() => document.querySelector('#telas .stats')?.textContent);
console.log('     estatísticas no Beto:', codec);

console.log('5) Ana encerra a sala → Beto volta para o início');
await ana.avaliar(`window.confirm = () => true; document.querySelector('#btn-sair').click(); 1`);
await beto.waitForFunction(() => !document.querySelector('#inicio').hidden, null, { timeout: 10000 }).catch(() => {});
ok(!(await beto.isHidden('#inicio')), 'Beto foi avisado: ' + (await beto.textContent('#aviso-inicio')));

await browser.newBrowserCDPSession().then((s) => s.send('Browser.close')).catch(() => {});
console.log(falhas ? `\n${falhas} falha(s)` : '\nTudo certo.');
process.exit(falhas ? 1 : 0);
