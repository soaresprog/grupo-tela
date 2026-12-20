// Teste ponta a ponta (Linux, sem janela): duas instâncias do Go Nate,
// cada uma com a interface numa aba de um Brave invisível (tela/câmera falsas).
// Sala em modo "rede local" numa porta de teste: nada vai para a internet.
//
// fase1: perfil (nome/cor/foto), sala fixa, chat, várias telas por pessoa,
//        som só do app escolhido, música na sala, silenciar por tela, trocar o
//        som no meio, reconectar sem duplicar.
// fase2: (depois de reiniciar a instância da Ana) a sala fixa continua lá, com
//        o mesmo código, e o Beto entra nela vazia.
// Uso: node e2e.mjs fase1|fase2 <cdp> <url-ana> <url-beto>
import { chromium } from 'playwright-core';
import { writeFileSync } from 'node:fs';

const [FASE, CDP, URL_ANA, URL_BETO] = process.argv.slice(2);
let falhas = 0;
const ok = (c, m) => { console.log((c ? '  ✔ ' : '  ✘ ') + m); if (!c) falhas++; };

const browser = await chromium.connectOverCDP(`http://127.0.0.1:${CDP}`);
const ctx = browser.contexts()[0] || await browser.newContext();
async function abrir(url, quem) {
  const pg = await ctx.newPage();
  await pg.setViewportSize({ width: 1280, height: 800 });
  pg.on('pageerror', (e) => console.log(`  [${quem}] erro JS: ${e.message}`));
  pg.on('dialog', (d) => d.accept());
  await pg.goto(url);
  await pg.waitForSelector('#btn-criar');
  return pg;
}
// energia (RMS) do som que chega numa tela do outro lado
async function energia(pg, seletorTile) {
  return pg.evaluate(async (sel) => {
    const v = document.querySelector(sel + ' video');
    if (!v || !v.srcObject || !v.srcObject.getAudioTracks().length) return -1;
    const ac = new AudioContext();
    const an = ac.createAnalyser(); an.fftSize = 2048;
    ac.createMediaStreamSource(v.srcObject).connect(an);
    const buf = new Float32Array(an.fftSize);
    let max = 0;
    for (let i = 0; i < 25; i++) {
      await new Promise((r) => setTimeout(r, 80));
      an.getFloatTimeDomainData(buf);
      let s = 0; for (const x of buf) s += x * x;
      max = Math.max(max, Math.sqrt(s / buf.length));
    }
    ac.close();
    return max;
  }, seletorTile);
}
async function compartilhar(pg, som) {
  await pg.click('#btn-compartilhar');
  await pg.waitForSelector('#dlg-tela[open]');
  await pg.waitForFunction((v) => [...document.querySelectorAll('#som-tela option')].some((o) => o.value === v), som, { timeout: 8000 }).catch(() => {});
  await pg.selectOption('#som-tela', som);
  await pg.selectOption('#qualidade', '720p30');
  await pg.click('#form-tela button[value=ok]');
}

if (FASE === 'fase1') {
  const ana = await abrir(URL_ANA, 'Ana');
  const beto = await abrir(URL_BETO, 'Beto');

  console.log('1) Identidade sem conta: identificador do aparelho + nome, cor e foto');
  const uidAna = await ana.evaluate(() => JSON.parse(localStorage.getItem('gt-perfil')).uid);
  const uidBeto = await beto.evaluate(() => JSON.parse(localStorage.getItem('gt-perfil')).uid);
  ok(/^[0-9a-f-]{36}$/.test(uidAna) && uidAna !== uidBeto, `cada aparelho gerou o seu (${uidAna.slice(0, 8)}… / ${uidBeto.slice(0, 8)}…)`);
  await ana.fill('#nome', 'Ana');
  await ana.click('#cores .cor:nth-child(4)');
  // foto: um PNG 2×2 vermelho
  writeFileSync('/tmp/gt-foto-teste.png', Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAFElEQVR4nGP8z8DAwMDAxMDAwAAAGv8B/1u4Z6QAAAAASUVORK5CYII=', 'base64'));
  await ana.setInputFiles('#arquivo-foto', '/tmp/gt-foto-teste.png');
  await ana.waitForFunction(() => JSON.parse(localStorage.getItem('gt-perfil')).foto.startsWith('data:image/jpeg'), null, { timeout: 5000 }).catch(() => {});
  const pfAna = await ana.evaluate(() => JSON.parse(localStorage.getItem('gt-perfil')));
  ok(pfAna.nome === 'Ana' && pfAna.cor === '#59d499' && pfAna.foto.startsWith('data:image/jpeg'), `perfil salvo no aparelho (cor ${pfAna.cor}, foto ${pfAna.foto.length} bytes)`);
  await beto.fill('#nome', 'Beto');

  console.log('2) Sala fixa + abrir na rede local');
  await ana.click('#btn-nova-fixa');
  await ana.fill('#fixa-nome', 'Turma do Teste');
  await ana.fill('#fixa-codigo', 'teste1');
  await ana.click('#form-fixa button[type=submit]');
  await ana.waitForSelector('#lista-salas li[data-codigo=TESTE1]', { timeout: 5000 }).catch(() => {});
  ok(await ana.isVisible('#lista-salas li[data-codigo=TESTE1]'), 'sala fixa TESTE1 aparece em "Salas deste PC"');
  await ana.click('#hospedagem button:has-text("Só rede local")');
  await ana.waitForSelector('#hospedagem .ponto.ligado', { timeout: 8000 }).catch(() => {});
  ok(await ana.isVisible('#hospedagem .ponto.ligado'), 'salas abertas na rede local: ' + (await ana.textContent('#hospedagem')));
  await ana.click('#lista-salas li[data-codigo=TESTE1] button:has-text("Entrar")');
  await ana.waitForSelector('#sala:not([hidden])');
  const codigo = (await ana.textContent('#sala-codigo')).trim();
  ok(/^[\d.]+:\d+-TESTE1$/.test(codigo), `código para os amigos: ${codigo}`);

  console.log('3) Beto entra com o código e vê a Ana com foto e cor');
  await beto.fill('#codigo', codigo);
  await beto.click('#btn-entrar');
  await beto.waitForFunction(() => document.querySelectorAll('#pessoas li').length === 2, null, { timeout: 8000 }).catch(() => {});
  ok((await beto.locator('#pessoas li').count()) === 2, 'Beto vê 2 pessoas');
  ok(await beto.evaluate(() => !!document.querySelector('#pessoas li:nth-child(2) .avatar img')), 'a foto da Ana aparece para o Beto');
  ok((await beto.textContent('#sala-nome')) === 'Turma do Teste', 'nome da sala fixa chega para quem entra');

  console.log('4) Chat de texto');
  await ana.click('#btn-chat');
  await ana.fill('#chat-texto', 'Oi Beto! <b>sem html</b>');
  await ana.press('#chat-texto', 'Enter');
  await beto.waitForFunction(() => document.querySelector('#chat-lista')?.textContent.includes('Oi Beto!'), null, { timeout: 5000 }).catch(() => {});
  ok(await beto.evaluate(() => document.querySelector('#chat-lista').textContent.includes('Oi Beto! <b>sem html</b>') && !document.querySelector('#chat-lista b b')),
    'mensagem chega ao Beto (como texto, sem virar HTML)');
  ok((await beto.textContent('#chat-novas')) === '1', 'contador de mensagens novas no botão do chat do Beto');
  await beto.click('#btn-chat');
  await beto.fill('#chat-texto', 'Oi Ana');
  await beto.press('#chat-texto', 'Enter');
  await ana.waitForFunction(() => document.querySelector('#chat-lista').textContent.includes('Oi Ana'), null, { timeout: 5000 }).catch(() => {});
  ok(await ana.evaluate(() => document.querySelector('#chat-lista').textContent.includes('Oi Ana')), 'resposta do Beto chega à Ana');
  await beto.click('#btn-fechar-chat');

  console.log('5) Várias telas da mesma pessoa + som só do app escolhido');
  await compartilhar(ana, 'app:TesteSilencioGT');   // tela 1: som de um app mudo
  await ana.waitForFunction(() => window.__gt.envios.size === 1, null, { timeout: 10000 }).catch(() => {});
  await compartilhar(ana, '');                       // tela 2: sem som
  await ana.waitForFunction(() => window.__gt.envios.size === 2, null, { timeout: 10000 }).catch(() => {});
  const telas = await beto.waitForFunction(() => {
    const vs = [...document.querySelectorAll('#telas .tile:not(.musica) video')].filter((v) => v.videoWidth > 0 && v.currentTime > 0);
    return vs.length >= 2 && vs.length;
  }, null, { timeout: 25000 }).then((h) => h.jsonValue()).catch(() => 0);
  ok(telas === 2, `Beto recebe as 2 telas da Ana ao mesmo tempo (${telas})`);
  const rotulos = await beto.$$eval('#telas .tile .quem span', (s) => s.map((x) => x.textContent));
  console.log('     rótulos no Beto:', rotulos.join(' | '));
  const e1 = await energia(beto, '#telas .tile:nth-of-type(2)');
  ok(e1 >= 0 && e1 < 0.01, `tela com som do app mudo chega muda (rms ${e1.toFixed(4)}) — o som do resto do PC não vaza`);

  console.log('6) Música na sala (som de um app só)');
  await ana.click('#btn-musica');
  await ana.waitForSelector('#dlg-musica[open]');
  await ana.waitForSelector('#lista-apps input[value="app:TesteTomGT"]', { timeout: 8000 }).catch(() => {});
  ok(await ana.isVisible('#lista-apps input[value="app:TesteTomGT"]'), 'o app que toca aparece na lista de música');
  await ana.check('#lista-apps input[value="app:TesteTomGT"]');
  await ana.click('#btn-tocar');
  await beto.waitForSelector('#telas .tile.musica', { timeout: 20000 }).catch(() => {});
  ok(await beto.isVisible('#telas .tile.musica'), 'Beto vê o cartão de música da Ana');
  await beto.waitForTimeout(1500);
  const em = await energia(beto, '#telas .tile.musica');
  ok(em > 0.05, `som da música chega ao Beto (rms ${em.toFixed(3)})`);

  console.log('7) Silenciar uma tela só, do lado de quem assiste');
  await beto.click('#telas .tile.musica .b-mudo');
  const mudos = await beto.$$eval('#telas .tile video', (vs) => vs.map((v) => v.muted));
  ok(mudos.filter(Boolean).length === 1 && (await beto.$eval('#telas .tile.musica video', (v) => v.muted)), `só a música ficou muda (${JSON.stringify(mudos)})`);
  ok(await ana.evaluate(() => [...window.__gt.envios.values()].length === 3), 'nada muda do lado da Ana (continua enviando 3)');
  await beto.click('#telas .tile.musica .b-mudo');
  ok(!(await beto.$eval('#telas .tile.musica video', (v) => v.muted)), 'clicar de novo volta o som');

  console.log('8) Trocar o som de uma tela no meio do compartilhamento');
  await ana.selectOption('#meus li:nth-child(1) select:last-of-type', 'app:TesteTomGT');
  await beto.waitForTimeout(2000);
  const e2 = await energia(beto, '#telas .tile:nth-of-type(2)');
  ok(e2 > 0.05, `a tela 1 passou a levar o som do app com tom (rms ${e2.toFixed(3)})`);

  console.log('9) Parar uma das telas');
  await ana.click('#meus li:nth-child(2) button[title="Parar de enviar"]');
  await beto.waitForFunction(() => document.querySelectorAll('#telas .tile').length === 2, null, { timeout: 10000 }).catch(() => {});
  ok((await beto.locator('#telas .tile').count()) === 2, 'Beto fica com 2 (1 tela + música)');

  console.log('10) Beto recarrega a janela: volta para a sala sem aparecer duplicado');
  await beto.reload();
  await beto.waitForFunction(() => !document.querySelector('#sala').hidden && document.querySelectorAll('#pessoas li').length === 2, null, { timeout: 15000 }).catch(() => {});
  await ana.waitForTimeout(1500);
  ok((await ana.locator('#pessoas li').count()) === 2, 'Ana continua vendo 2 pessoas (o servidor reconheceu o mesmo aparelho)');
  const uidDepois = await beto.evaluate(() => JSON.parse(localStorage.getItem('gt-perfil')).uid);
  ok(uidDepois === uidBeto, 'o identificador do Beto é o mesmo depois de recarregar');
  ok(await beto.evaluate(() => document.querySelector('#chat-lista').textContent.includes('Oi Ana')), 'o histórico do chat volta junto');
  const tilesDepois = await beto.waitForFunction(() => document.querySelectorAll('#telas .tile').length === 2 && 2, null, { timeout: 20000 }).then((h) => h.jsonValue()).catch(() => 0);
  ok(tilesDepois === 2, 'e as telas da Ana voltam a aparecer');

  await ana.screenshot({ path: '/tmp/gt-teste/e2e-ana.png' });
  await beto.screenshot({ path: '/tmp/gt-teste/e2e-beto.png' });
  writeFileSync('/tmp/gt-teste/codigo.txt', codigo);
} else {
  console.log('11) Depois de reiniciar o programa da Ana: a sala fixa continua');
  const ana = await abrir(URL_ANA, 'Ana');
  await ana.waitForSelector('#lista-salas li[data-codigo=TESTE1]', { timeout: 5000 }).catch(() => {});
  ok(await ana.isVisible('#lista-salas li[data-codigo=TESTE1]'), 'TESTE1 continua em "Salas deste PC"');
  await ana.click('#hospedagem button:has-text("Só rede local")');
  await ana.waitForSelector('#hospedagem .ponto.ligado', { timeout: 8000 }).catch(() => {});
  const codigo = (await import('node:fs')).readFileSync('/tmp/gt-teste/codigo.txt', 'utf8');
  const beto = await abrir(URL_BETO, 'Beto');
  await beto.evaluate(() => sessionStorage.removeItem('gt-sala'));
  await beto.goto(URL_BETO);
  await beto.waitForSelector('#btn-entrar');
  await beto.fill('#codigo', codigo);
  await beto.click('#btn-entrar');
  await beto.waitForFunction(() => window.__gt.meuId != null, null, { timeout: 10000 }).catch(() => {});
  ok(await beto.evaluate(() => window.__gt.meuId != null && document.querySelectorAll('#pessoas li').length === 1),
    `Beto entra na sala fixa vazia com o mesmo código (${codigo})`);
  await ana.waitForFunction(() => document.querySelector('#lista-salas li[data-codigo=TESTE1]')?.textContent.includes('Beto'), null, { timeout: 8000 }).catch(() => {});
  ok(await ana.evaluate(() => document.querySelector('#lista-salas li[data-codigo=TESTE1]').textContent.includes('1 na sala (Beto)')),
    'a tela inicial da Ana mostra quem está na sala');
}

await browser.close().catch(() => {});
console.log(falhas ? `\n${falhas} falha(s)` : '\nTudo certo.');
process.exit(falhas ? 1 : 0);
