// Fechar a janela não derruba a sala permanente, e um adm aceita quem pede para entrar.
// Três PCs de mentira (janela Qt invisível, rede local). Uso: testes/rodar-e2e-segundo-plano.sh
import { spawn } from 'node:child_process';
import fs from 'node:fs';
const [bin, pasta, prints] = process.argv.slice(2);
const espera = (ms) => new Promise((r) => setTimeout(r, ms));
const ate = async (nome, f, ms = 15000) => {
  const fim = Date.now() + ms; let v;
  while (Date.now() < fim) { try { if ((v = await f())) { console.log('ok  ', nome); return v; } } catch {} await espera(150); }
  console.log('FALHOU', nome); fecharTudo(); process.exit(1);
};
const pcs = [];
function fecharTudo() { for (const p of pcs) p.proc.kill(); }
function pc(nome, n) {
  const raiz = `${pasta}/${nome}`, cfg = `${raiz}/cfg/go-nate`;
  fs.mkdirSync(cfg, { recursive: true });
  const env = { ...process.env, XDG_CONFIG_HOME: `${raiz}/cfg`, XDG_CACHE_HOME: `${raiz}/cache`, XDG_DATA_HOME: `${raiz}/dados`,
    GN_SEM_ATUALIZACAO: '1', GN_MQTT: 'nenhum', QT_QPA_PLATFORM: 'offscreen', WAYLAND_DISPLAY: '', QTWEBENGINE_REMOTE_DEBUGGING: String(9440 + n) };
  const abrir = () => spawn(bin, ['-porta-ui', String(47950 + n), '-porta-lan', String(8800 + n)], { env, stdio: ['ignore', fs.openSync(`${raiz}/log`, 'a'), fs.openSync(`${raiz}/log`, 'a')] });
  delete env.DISPLAY;   // com captura "portal" e sem tela, a janela Qt fica mesmo invisível
  fs.writeFileSync(`${cfg}/config.json`, '{"captura":"portal"}');
  const p = { nome, cfg, abrir, proc: null, porta: 9440 + n, ui: 47950 + n };
  p.iniciar = () => { p.proc = abrir(); pcs.push(p); };
  p.pagina = async () => (await (await fetch(`http://127.0.0.1:${p.porta}/json`)).json()).find((x) => x.type === 'page' && x.url.includes(':' + p.ui));
  p.cdp = async (metodo, params = {}) => {
    const ws = new WebSocket((await p.pagina()).webSocketDebuggerUrl);
    await new Promise((ok, ruim) => { ws.onopen = ok; ws.onerror = ruim; });
    ws.send(JSON.stringify({ id: 1, method: metodo, params }));
    const r = await new Promise((ok) => { ws.onmessage = (e) => { const m = JSON.parse(e.data); if (m.id === 1) ok(m.result); }; ws.onclose = () => ok(null); });
    ws.close(); return r;
  };
  p.js = async (e) => (await p.cdp('Runtime.evaluate', { expression: e, awaitPromise: true, returnByValue: true }))?.result?.value;
  p.foto = async (a) => { if (prints) fs.writeFileSync(`${prints}/${a}.png`, Buffer.from((await p.cdp('Page.captureScreenshot')).data, 'base64')); };
  p.pronto = () => ate(`${nome}: janela aberta`, () => p.js(`document.querySelector('#versao')?.textContent && !document.querySelector('#nome').disabled`));
  p.entrar = (cod) => p.js(`document.querySelector('#nome').value='${nome}'; document.querySelector('#nome').oninput(); document.querySelector('#codigo').value='${cod}'; document.querySelector('#btn-entrar').click()`);
  return p;
}
const dona = pc('Dona', 0), ana = pc('Ana', 1), caio = pc('Caio', 2);
fs.writeFileSync(`${dona.cfg}/config.json`, '{"abrirSalas":"lan","captura":"portal"}');
fs.writeFileSync(`${dona.cfg}/salas.json`, '[{"codigo":"TURMA","nome":"Turma","permanente":true,"criadaEm":1}]');
for (const p of [dona, ana, caio]) p.iniciar();
await Promise.all([dona, ana, caio].map((p) => p.pronto()));
const codigo = await ate('sala aberta sozinha', () => dona.js(`codigoCompleto('TURMA')`));
await dona.js(`document.querySelector('#nome').value='Dona'; document.querySelector('#nome').oninput(); document.querySelector('#lista-salas .primario').click()`);
await ate('Dona na sala', () => dona.js(`meuId != null`));
await ana.entrar(codigo);
await ate('Dona vê o pedido', () => dona.js(`!!document.querySelector('#pedidos [data-acao=aceitar]')`));
await dona.js(`document.querySelector('#pedidos [data-acao=aceitar]').click()`);
await ate('Ana entrou', () => ana.js(`meuId != null`));
await ate('Dona dá adm no botão', () => dona.js(`(() => { const b = document.querySelector('[data-acao=dar-adm]'); if (b) b.click(); return !!b; })()`));
await ate('Ana virou adm', () => ana.js(`sala.adm === true`));
await ate('Dona vê o adm', () => dona.js(`!!document.querySelector('[data-acao=tirar-adm].ativo')`));
await dona.foto('dona-sala');
await dona.js(`abrirConfig()`); await espera(400); await dona.foto('dona-config');
await ate('opção ligada por padrão', () => dona.js(`document.querySelector('#cfg-manter').checked`));

const idAna = await ana.js('meuId');
dona.cdp('Page.close').catch(() => {});
await ate('janela da Dona fechou', async () => !(await fetch(`http://127.0.0.1:${dona.porta}/json`).catch(() => null)));
await espera(1500);
await ate('Ana continua na mesma conexão', async () => dona.proc.exitCode === null && (await ana.js('meuId')) === idAna && (await ana.js('ws.readyState')) === 1);
await caio.entrar(codigo);
await ate('Caio espera', () => caio.js(`!document.querySelector('#espera-aprovacao').hidden`));
await ate('Ana vê o pedido, sem Bloquear', () => ana.js(`!!document.querySelector('#pedidos [data-acao=aceitar]') && !document.querySelector('#pedidos [data-acao=bloquear]')`));
await ana.foto('ana-pedido');
await espera(2500);
await ate('o pedido não some sozinho', () => ana.js(`!!document.querySelector('#pedidos [data-acao=aceitar]')`));
await ana.js(`document.querySelector('#pedidos [data-acao=aceitar]').click()`);
await ate('Caio entrou com a janela da Dona fechada', () => caio.js(`meuId != null`));
await ate('o pedido saiu da tela da Ana', () => ana.js(`document.querySelector('#pedidos').hidden`));

const segunda = dona.abrir();
await ate('abrir de novo usa o mesmo programa', () => segunda.exitCode === 0 && dona.proc.exitCode === null);
await dona.pronto();
await ate('a Dona vê quem está na sala e quem aceitou', () => dona.js(`(async () => { await atualizarInicio(); const r = await api('acesso'); return estadoApp.salas[0].pessoas === 2 && r.pessoas.some((p) => p.nome === 'Caio' && p.por === 'Ana'); })()`));
await dona.js(`abrirAcesso(estadoApp.salas[0])`); await espera(500); await dona.foto('dona-acesso');
const inst = `${dona.cfg}/instancia.json`;
await ate('instancia.json só para o dono', () => (fs.statSync(inst).mode & 0o077) === 0);
await dona.js(`api('encerrar', {})`);
await ate('Encerrar fecha tudo', () => dona.proc.exitCode === 0 && !fs.existsSync(inst));
await ate('Ana foi avisada', () => ana.js(`/fechada/.test(document.querySelector('#aviso-inicio')?.textContent || '')`));
// sem sala permanente, fechar a janela encerra como sempre
caio.cdp('Page.close').catch(() => {});
await ate('sem sala permanente, fechar encerra', () => caio.proc.exitCode === 0);
fecharTudo(); console.log('PASSOU'); process.exit(0);
