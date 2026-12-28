// Go Nate — cliente. Malha P2P: cada par de pessoas tem uma
// RTCPeerConnection; cada coisa que alguém envia (uma tela, uma janela, uma
// música) é um MediaStream próprio, com vídeo (se tiver) + uma faixa de som.
// Negociação no padrão "perfect negotiation" (qualquer um pode enviar).
'use strict';

const $ = (s, r = document) => r.querySelector(s);
const QUALIDADES = {
  '720p30':  { w: 1280, h: 720,  fps: 30, kbps: 2500 },
  '1080p30': { w: 1920, h: 1080, fps: 30, kbps: 4500 },
  '1080p60': { w: 1920, h: 1080, fps: 60, kbps: 8000 },
  '1440p60': { w: 2560, h: 1440, fps: 60, kbps: 12000 },
};
// cores de perfil (identificam a pessoa no chat e no avatar)
const CORES = ['#ff6363', '#ffb35c', '#f5d65b', '#59d499', '#56c2ff', '#8f8cff', '#e07be0', '#e6e6e6'];
const MAX_ENVIOS = 4;          // telas/janelas/músicas ao mesmo tempo por pessoa
const TOKEN = new URLSearchParams(location.search).get('t') || sessionStorage.getItem('gt-token') || '';
sessionStorage.setItem('gt-token', TOKEN);

let cfgRTC = { iceServers: [{ urls: 'stun:stun.l.google.com:19302' }] };
let estadoApp = {};            // /api/estado
let ws = null, meuId = null, saindo = false, jaConectou = false, tentativas = 0;
let sala = null;               // { codigo, nome, permanente, url, anfitriao, texto }
const pares = new Map();       // id -> par
const envios = new Map();      // sid -> o que eu estou enviando
let ctxAudio = null, workletPronto = null;
let appsCache = [];            // apps tocando som (para os seletores)
let chatNovas = 0;
let perfil = carregarPerfil();
const toastEl = document.getElementById('toast');
// telas que EU escondi (só no meu PC): por tela (sid) ou todas de uma pessoa (uid)
const ocultos = carregarOcultos();

// ---------------- utilidades ----------------

function toast(msg, ms = 4000) {
  const t = toastEl;
  t.textContent = msg; t.hidden = false;
  clearTimeout(toast._t);
  toast._t = setTimeout(() => (t.hidden = true), ms);
}
function enviar(obj) { if (ws && ws.readyState === 1) ws.send(JSON.stringify(obj)); }
function podeCompartilhar() { return !!(navigator.mediaDevices && navigator.mediaDevices.getDisplayMedia); }
async function api(caminho, corpo) {
  const r = await fetch('/api/' + caminho, {
    method: corpo ? 'POST' : 'GET',
    headers: { 'X-GT-Token': TOKEN, 'Content-Type': 'application/json' },
    body: corpo ? JSON.stringify(corpo) : undefined,
  });
  const j = await r.json().catch(() => ({}));
  return { status: r.status, ...j };
}
function el(tag, cls, txt) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (txt != null) e.textContent = txt;
  return e;
}
function botao(icn, titulo, cls = 'fantasma icone-so') {
  const b = el('button', cls);
  b.type = 'button'; b.title = titulo; b.setAttribute('aria-label', titulo);
  b.innerHTML = icone(icn);
  return b;
}
function hora(ms) { return new Date(ms).toLocaleTimeString('pt-BR', { hour: '2-digit', minute: '2-digit' }); }
async function copiar(txt, msg) {
  try { await navigator.clipboard.writeText(txt); toast(msg); }
  catch { prompt('Copie o código:', txt); }
}

// ---------------- perfil (identidade sem conta) ----------------
// Cada aparelho gera o próprio identificador e guarda aqui (localStorage do
// programa). O servidor usa esse id para reconhecer a mesma pessoa que
// reconecta; o IP não é usado (muda e pode ser dividido por várias pessoas).

function novoUID() {
  if (crypto.randomUUID) return crypto.randomUUID();
  const h = [...crypto.getRandomValues(new Uint8Array(16))].map((x) => x.toString(16).padStart(2, '0')).join('');
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}
function carregarPerfil() {
  let p = {};
  try { p = JSON.parse(localStorage.getItem('gt-perfil') || '{}') || {}; } catch {}
  if (!/^[A-Za-z0-9-]{8,64}$/.test(p.uid || '')) p.uid = novoUID();
  p.nome = (p.nome || localStorage.getItem('gt-nome') || '').slice(0, 32);
  if (!CORES.includes(p.cor)) p.cor = CORES[parseInt(p.uid.replace(/-/g, '').slice(0, 6), 16) % CORES.length];
  if (typeof p.foto !== 'string' || !p.foto.startsWith('data:image/')) p.foto = '';
  localStorage.setItem('gt-perfil', JSON.stringify(p));
  return p;
}
function salvarPerfil() {
  localStorage.setItem('gt-perfil', JSON.stringify(perfil));
  renderPerfil();
  if (meuId != null) { enviar({ t: 'perfil', perfil }); renderPessoas(); }
}
function avatar(p, tam) {
  const d = el('span', 'avatar');
  d.style.background = p?.cor || '#9c9c9d';
  if (p?.foto && /^data:image\/(jpeg|png|webp);base64,/.test(p.foto)) {
    const img = new Image(); img.alt = ''; img.src = p.foto; d.appendChild(img);
  } else d.textContent = ((p?.nome || '?').trim()[0] || '?').toUpperCase();
  if (tam) { d.style.width = d.style.height = tam + 'px'; d.style.fontSize = Math.round(tam * 0.42) + 'px'; }
  return d;
}
function renderPerfil() {
  $('#avatar-perfil').replaceChildren(avatar(perfil, 80));
  $('#meu-uid').textContent = perfil.uid.slice(0, 8);
  $('#btn-tirar-foto').hidden = !perfil.foto;
  const cores = $('#cores');
  if (!cores.children.length) {
    for (const c of CORES) {
      const b = el('button', 'cor');
      b.type = 'button'; b.style.background = c; b.dataset.cor = c;
      b.setAttribute('role', 'radio'); b.setAttribute('aria-label', 'Cor ' + c);
      b.onclick = () => { perfil.cor = c; salvarPerfil(); };
      cores.appendChild(b);
    }
  }
  for (const b of cores.children) b.setAttribute('aria-checked', String(b.dataset.cor === perfil.cor));
}
// Foto: recorta no meio, reduz para 128×128 e guarda como JPEG (~5–15 KB).
async function usarFoto(arquivo) {
  if (!arquivo || !arquivo.type.startsWith('image/')) return;
  const url = URL.createObjectURL(arquivo);
  try {
    const img = new Image();
    await new Promise((ok, erro) => { img.onload = ok; img.onerror = erro; img.src = url; });
    const c = document.createElement('canvas');
    c.width = c.height = 128;
    const s = Math.min(img.naturalWidth, img.naturalHeight);
    c.getContext('2d').drawImage(img, (img.naturalWidth - s) / 2, (img.naturalHeight - s) / 2, s, s, 0, 0, 128, 128);
    let q = 0.85, d;
    do { d = c.toDataURL('image/jpeg', q); q -= 0.1; } while (d.length > 45000 && q > 0.3);
    perfil.foto = d;
    salvarPerfil();
  } catch { toast('Não consegui abrir essa imagem.'); }
  finally { URL.revokeObjectURL(url); }
}

// ---------------- código da sala ----------------
// Código = "<endereço>-<SALA>".
//  · versão antiga: palavras-do-tunel-K7Q2XM  -> /sala-remota deste programa, que repassa para wss://palavras-do-tunel.trycloudflare.com/ws
//  · rede local: 192.168.1.8:8790-K7Q2XM   -> ws://192.168.1.8:8790/ws?sala=K7Q2XM
//  · internet:   gn-<identidade do PC>-K7Q2XM -> /sala-remota deste programa (servidores MQTT; ver mqtt.go)
function lerCodigo(txt) {
  txt = String(txt || '').trim().replace(/^[a-z]+:\/\//i, '').replace(/\s+/g, '').replace(/\/+$/, '');
  const i = txt.lastIndexOf('-');
  if (i < 1) return null;
  let base = txt.slice(0, i).replace(/\.trycloudflare\.com$/i, '');
  const codigo = txt.slice(i + 1).toUpperCase();
  if (!/^[A-Z0-9]{4,12}$/.test(codigo)) return null;
  const fixo = base.toLowerCase().match(/^gn-([a-z2-7]{16})$/);
  if (fixo) return { url: `ws://${location.host}/sala-remota?id=${fixo[1]}&sala=${codigo}&t=${TOKEN}`, fixo: fixo[1], codigo, texto: `gn-${fixo[1]}-${codigo}` };
  if (/[.:]/.test(base)) {
    if (!/^[\w.-]+(:\d+)?$/.test(base)) return null;
    if (!/:\d+$/.test(base)) base += ':8790';
    return { url: `ws://${base}/ws?sala=${codigo}`, codigo, texto: `${base}-${codigo}` };
  }
  if (!/^[a-z0-9-]+$/i.test(base)) return null;
  base = base.toLowerCase();
  return { url: `ws://${location.host}/sala-remota?tunel=${base}&sala=${codigo}&t=${TOKEN}`, codigo, texto: `${base}-${codigo}` };
}
function codigoCompleto(codigo) {
  const h = estadoApp.hospedagem;
  if (!h) return '';
  return `${h.modo === 'internet' && h.fixo ? h.fixo : h.endereco}-${codigo}`;
}

// ---------------- tela inicial ----------------

async function iniciar() {
  pintarIcones();
  renderPerfil();
  $('#nome').value = perfil.nome;
  $('#nome').oninput = () => { perfil.nome = $('#nome').value.slice(0, 32); salvarPerfil(); };
  $('#btn-foto').onclick = $('#btn-foto2').onclick = () => $('#arquivo-foto').click();
  $('#arquivo-foto').onchange = (e) => { usarFoto(e.target.files[0]); e.target.value = ''; };
  $('#btn-tirar-foto').onclick = () => { perfil.foto = ''; salvarPerfil(); };

  const aviso = sessionStorage.getItem('gt-aviso');
  if (aviso) { $('#aviso-inicio').textContent = aviso; sessionStorage.removeItem('gt-aviso'); }

  $('#btn-entrar').onclick = () => entrarComCodigo($('#codigo').value);
  $('#codigo').onkeydown = (e) => { if (e.key === 'Enter') entrarComCodigo($('#codigo').value); };
  const tipoSala = () => document.querySelector('input[name="tipo-sala"]:checked')?.value || 'temp';
  const mostrarTipo = () => {
    const fixa = tipoSala() === 'fixa';
    $('#campo-codigo').hidden = !fixa;
    $('#dica-tipo').textContent = fixa
      ? 'Permanente: o código nunca muda e a sala continua existindo mesmo vazia. Os amigos entram mesmo com a janela fechada (o PC precisa estar ligado), e você ou um adm aceita cada um na primeira vez.'
      : 'Temporária: some alguns minutos depois que todo mundo sai.';
  };
  document.querySelectorAll('input[name="tipo-sala"]').forEach((r) => { r.onchange = mostrarTipo; });
  mostrarTipo();
  $('#form-fixa').onsubmit = (e) => { e.preventDefault(); if (tipoSala() === 'fixa') criarFixa(); else criarRapida(); };

  $('#previa-cheia').onclick = () => toggleMaxi($('#minha-previa'));
  $('#btn-copiar').onclick =() => copiar($('#sala-codigo').textContent, 'Código copiado. Mande para os amigos!');
  $('#btn-sair').onclick = sairDaSala;
  $('#btn-compartilhar').onclick = compartilharTela;
  $('#btn-musica').onclick = tocarMusica;
  $('#btn-chat').onclick = () => abrirChat($('#chat').hidden);
  $('#btn-fechar-chat').onclick = () => abrirChat(false);
  $('#chat-form').onsubmit = (e) => {
    e.preventDefault();
    const t = $('#chat-texto').value.trim();
    if (!t) return;
    if (!ws || ws.readyState !== 1) { toast('Sem conexão com a sala agora.'); return; }
    enviar({ t: 'chat', texto: t });
    $('#chat-texto').value = '';
  };
  for (const b of document.querySelectorAll('.btn-atualizar-apps')) b.onclick = () => atualizarApps(true);
  for (const b of document.querySelectorAll('.btn-config')) b.onclick = abrirConfig;
  $('#btn-reabrir').onclick = reabrirPrograma;
  $('#cfg-manter').onchange = async (e) => {
    const r = await api('config', { fecharTudo: !e.target.checked }).catch(() => ({ erro: 'o programa não respondeu' }));
    if (r.erro) { e.target.checked = !e.target.checked; toast('Não deu certo: ' + r.erro + '.'); }
    else atualizarInicio();
  };
  $('#btn-encerrar').onclick = async () => {
    if (!confirm('Encerrar o Go Nate? As salas deste PC fecham e quem está nelas cai.')) return;
    saindo = true; await api('encerrar', {}).catch(() => {});
  };
  $('#btn-procurar-atualizacao').onclick = procurarAtualizacao;
  $('#btn-cfg-atualizar').onclick = atualizarAgora;
  $('#aa-atualizar').onclick = atualizarAgora;
  $('#aa-depois').onclick = () => {
    const v = estadoApp.atualizacao?.nova?.versao;
    if (v) sessionStorage.setItem('gt-adiar', v);
    $('#aviso-atualizacao').hidden = true;
  };

  fetch('/config.json').then((r) => r.json()).then((c) => (cfgRTC = c)).catch(() => {});
  await atualizarInicio();
  $('#versao').textContent = estadoApp.versao ? 'v' + estadoApp.versao : '';
  acompanharAtualizacao();

  setInterval(() => { if (!$('#inicio').hidden) atualizarInicio(); }, 4000);
  setInterval(async () => { // o túnel pode ter sido reaberto com outro endereço
    if (!sala || !sala.anfitriao) return;
    const e = await api('estado').catch(() => null);
    if (e && e.versao) { estadoApp = e; renderCabecalhoSala(); }
  }, 10000);

  verPedidos(); setInterval(verPedidos, 2000);

  // a janela foi recarregada com uma sala aberta: volta para ela
  const salva = sessionStorage.getItem('gt-sala');
  if (salva && perfil.nome) { try { return abrirSala(JSON.parse(salva)); } catch {} }
  (perfil.nome ? $('#codigo') : $('#nome')).focus();
}

async function atualizarInicio() {
  estadoApp = await api('estado').catch(() => ({})) || {};
  if (estadoApp.atualizacao) renderAtualizacao(estadoApp.atualizacao);
  renderHospedagem();
  renderSalas();
  renderEntradas();
}

// ---------------- salas que a pessoa já entrou (ficam salvas neste PC) ----------------
const CHAVE_ENTRADAS = 'gt-entradas';
function lerEntradas() {
  try { const l = JSON.parse(localStorage.getItem(CHAVE_ENTRADAS) || '[]'); return Array.isArray(l) ? l : []; } catch { return []; }
}
function salvarEntrada(texto) {
  if (!texto) return;
  const lista = [texto, ...lerEntradas().filter((t) => t !== texto)].slice(0, 8);
  localStorage.setItem(CHAVE_ENTRADAS, JSON.stringify(lista));
}
// Entrou numa sala permanente por um endereço temporário (que deixa de valer):
// guarda o código que não muda no lugar dos antigos da mesma sala.
function trocarEntradaPorFixa(codigoFixo, codigo) {
  const lista = lerEntradas().filter((t) => t.startsWith('gn-') || !t.endsWith('-' + codigo));
  localStorage.setItem(CHAVE_ENTRADAS, JSON.stringify(lista));
  salvarEntrada(codigoFixo);
}
function renderEntradas() {
  const ul = $('#lista-entradas');
  ul.replaceChildren();
  const lista = lerEntradas();
  $('#sem-entradas').hidden = lista.length > 0;
  for (const texto of lista) {
    const li = el('li');
    const ic = el('span', 'avatar'); ic.style.background = 'var(--graphite)'; ic.style.color = 'var(--ash)';
    ic.innerHTML = icone('hash');
    const info = el('div', 'sala-info');
    info.appendChild(el('b', 'mono', texto));
    info.appendChild(el('span', 'mono', texto.startsWith('gn-') ? 'entrou antes · o código não muda' : 'código antigo · pode ter mudado'));
    const entrar = el('button', 'primario', 'Entrar'); entrar.type = 'button';
    entrar.onclick = () => entrarComCodigo(texto);
    const tirar = botao('x', 'Tirar esta sala da lista', 'fantasma icone-so');
    tirar.onclick = () => {
      localStorage.setItem(CHAVE_ENTRADAS, JSON.stringify(lerEntradas().filter((t) => t !== texto)));
      renderEntradas();
    };
    li.append(ic, info, entrar, tirar);
    ul.appendChild(li);
  }
}

function renderHospedagem() {
  const h = estadoApp.hospedagem, box = $('#hospedagem');
  box.replaceChildren();
  const ponto = el('span', 'ponto' + (h ? ' ligado' : ''));
  box.appendChild(ponto);
  if (h) {
    box.appendChild(el('span', '', h.modo === 'lan' ? `Salas abertas na rede local (${h.endereco})` : 'Salas abertas pela internet'));
    const b = el('button', 'fantasma', 'Parar');
    b.type = 'button'; b.title = 'Fecha o acesso dos amigos às salas deste PC';
    b.onclick = async () => {
      if (estadoApp.pessoas && !confirm('Quem está nas salas deste PC vai cair. Parar mesmo?')) return;
      await api('parar', {}); atualizarInicio();
    };
    box.appendChild(b);
    if (estadoApp.ficaAberto) box.appendChild(el('span', '', 'As permanentes continuam abertas com a janela fechada'));
  } else {
    box.appendChild(el('span', '', 'Salas deste PC fechadas para os amigos'));
    const b1 = el('button', 'fantasma', 'Abrir pela internet'); b1.type = 'button';
    b1.onclick = () => hospedar('internet').then(atualizarInicio);
    const b2 = el('button', 'fantasma', 'Só rede local'); b2.type = 'button';
    b2.onclick = () => hospedar('lan').then(atualizarInicio);
    box.append(b1, b2);
  }
}

function renderSalas() {
  const ul = $('#lista-salas');
  ul.replaceChildren();
  const salas = estadoApp.salas || [];
  $('#sem-salas').hidden = salas.length > 0;
  for (const s of salas) {
    const li = el('li');
    li.dataset.codigo = s.codigo;
    const ic = el('span', 'avatar'); ic.style.background = 'var(--graphite)'; ic.style.color = 'var(--ash)';
    ic.innerHTML = icone(s.permanente ? 'pin' : 'hash');
    const info = el('div', 'sala-info');
    info.appendChild(el('b', '', s.nome));
    const pessoas = s.pessoas ? ` · ${s.pessoas} na sala (${s.nomes.join(', ')})` : ' · vazia';
    info.appendChild(el('span', 'mono', (s.permanente ? 'fixa · ' : 'rápida · ') + s.codigo + pessoas));
    const entrar = el('button', 'primario', 'Entrar'); entrar.type = 'button';
    entrar.onclick = () => entrarMinhaSala(s);
    const cop = botao('copy', 'Copiar o código para os amigos');
    cop.onclick = () => {
      const c = codigoCompleto(s.codigo);
      if (!c) { toast('Abra as salas pela internet ou na rede local (lá em cima) para ter o código dos amigos.'); return; }
      copiar(c, 'Código copiado.');
    };
    const apagar = botao('trash', s.permanente ? 'Apagar a sala fixa' : 'Encerrar a sala', 'fantasma icone-so perigo');
    apagar.onclick = async () => {
      if (!confirm(s.permanente ? `Apagar a sala fixa “${s.nome}”? O código deixa de funcionar.` : `Encerrar a sala “${s.nome}”?`)) return;
      await api('apagar', { codigo: s.codigo }); atualizarInicio();
    };
    const acesso = botao('users', 'Quem pode entrar');
    acesso.onclick = () => abrirAcesso(s);
    li.append(ic, info, entrar, cop, acesso, apagar);
    ul.appendChild(li);
  }
}

function pegarNome() {
  perfil.nome = $('#nome').value.trim().slice(0, 32);
  if (!perfil.nome) { $('#aviso-inicio').textContent = 'Digite seu nome no perfil.'; $('#nome').focus(); return false; }
  salvarPerfil();
  $('#aviso-inicio').textContent = '';
  return true;
}

function carregando(msg) {
  const c = $('#carregando');
  c.hidden = !msg; c.textContent = msg || '';
  for (const b of document.querySelectorAll('#inicio button')) b.disabled = !!msg;
}

// hospedar: deixa as salas deste PC acessíveis aos amigos.
async function hospedar(modo, baixar = false) {
  carregando(modo === 'internet' ? 'Abrindo as salas na internet… ' : 'Abrindo as salas na rede local…');
  try {
    const r = await api('hospedar', { modo, baixar });
    if (r.precisaBaixar) {
      carregando('');
      if (confirm('Nenhum servidor de encontro respondeu. Para abrir pelo caminho de reserva o Go Nate precisa baixar o "cloudflared" ' +
                  '(programa oficial e gratuito da Cloudflare, uns 40 MB). Só na primeira vez. Baixar agora?'))
        return hospedar(modo, true);
      return false;
    }
    if (r.erro) throw new Error(r.erro);
    localStorage.setItem('gt-modo', modo);
    estadoApp.hospedagem = r;
    return true;
  } catch (e) {
    $('#aviso-inicio').textContent = 'Não consegui abrir as salas para os amigos: ' + e.message;
    return false;
  } finally { carregando(''); }
}
async function garantirHospedagem() {
  if (estadoApp.hospedagem) return true;
  return hospedar(localStorage.getItem('gt-modo') || 'internet');
}

async function criarRapida() {
  if (!pegarNome()) return;
  const aberto = await garantirHospedagem();
  const r = await api('sala', { nome: $('#fixa-nome').value, permanente: false });
  $('#fixa-nome').value = '';
  if (r.erro) { $('#aviso-inicio').textContent = r.erro; return; }
  await atualizarInicio();
  abrirSala({ codigo: r.codigo, nome: r.nome, permanente: false, anfitriao: true, url: `${estadoApp.local}?sala=${r.codigo}` });
  if (!aberto) toast('A sala abriu só neste PC: os amigos ainda não conseguem entrar.', 7000);
}

async function criarFixa() {
  if (!pegarNome()) return;
  const r = await api('sala', { nome: $('#fixa-nome').value, codigo: $('#fixa-codigo').value, permanente: true });
  if (r.erro) { $('#aviso-inicio').textContent = r.erro; return; }
  $('#fixa-nome').value = ''; $('#fixa-codigo').value = '';
  $('#aviso-inicio').textContent = '';
  // a sala já está gravada: abre para os amigos e entra nela
  await entrarMinhaSala(r);
}

async function entrarMinhaSala(s) {
  if (!pegarNome()) return;
  const aberto = await garantirHospedagem();
  await atualizarInicio();
  abrirSala({ codigo: s.codigo, nome: s.nome, permanente: s.permanente, anfitriao: true, url: `${estadoApp.local}?sala=${s.codigo}` });
  if (!aberto) toast('A sala abriu só neste PC: os amigos ainda não conseguem entrar.', 7000);
}

function entrarComCodigo(txt) {
  if (!pegarNome()) return;
  const c = lerCodigo(txt);
  if (!c) { $('#aviso-inicio').textContent = 'Código inválido. Ele tem este formato: palavras-separadas-por-traço-ABC123'; $('#codigo').focus(); return; }
  salvarEntrada(c.texto);
  renderEntradas();
  abrirSala({ codigo: c.codigo, nome: '', permanente: false, anfitriao: false, url: c.url, texto: c.texto, fixo: c.fixo });
}

function abrirSala(s) {
  sala = s;
  sessionStorage.setItem('gt-sala', JSON.stringify(s));
  $('#inicio').hidden = true;
  $('#sala').hidden = false;
  renderCabecalhoSala();
  if (!podeCompartilhar()) {
    $('#btn-compartilhar').disabled = true;
    $('#btn-compartilhar').title = 'Este sistema não permite capturar a tela.';
  }
  conectar();
  renderPessoas();
}

function renderCabecalhoSala() {
  const codigo = sala.anfitriao ? (codigoCompleto(sala.codigo) || sala.codigo) : sala.texto;
  $('#sala-nome').textContent = sala.nome || 'Sala';
  $('#sala-codigo').textContent = codigo;
  $('#sala-fixa').hidden = !sala.permanente;
  const h = estadoApp.hospedagem;
  $('#sala-modo').textContent = !sala.anfitriao ? '' : !h ? '· só neste PC (abra para os amigos na tela inicial)'
    : h.modo === 'lan' ? '· sua sala, rede local' : '· sua sala, pela internet';
  $('#btn-sair').lastElementChild.textContent = sala.anfitriao && !sala.permanente ? 'Encerrar sala' : 'Sair';
  document.title = ($('#pedidos').hidden ? '' : '● ') + (sala.nome ? sala.nome + ' — ' : '') + 'Go Nate';
}

async function sairDaSala() {
  if (sala.anfitriao && !sala.permanente) {
    if (pares.size && !confirm('Encerrar a sala? Todo mundo será desconectado.')) return;
    saindo = true;
    await api('apagar', { codigo: sala.codigo }).catch(() => {});
  }
  voltarInicio();
}

function voltarInicio(aviso) {
  saindo = true;
  for (const sid of [...envios.keys()]) pararEnvio(sid, false);
  if (aviso) sessionStorage.setItem('gt-aviso', aviso);
  sessionStorage.removeItem('gt-sala');
  try { ws && ws.close(); } catch {}
  location.href = '/?t=' + TOKEN;
}

// ---------------- sinalização ----------------

function conectar() {
  if (sala.fixo && !jaConectou) toast('Procurando a sala…', 15000);
  const este = new WebSocket(sala.url);
  ws = este;
  // Quem hospeda manda um desafio e este PC responde assinado (acesso.go). Versões
  // antigas não mandam: nos códigos antigos, segue sem ele depois de um tempo.
  let apresentado = false;
  const apresentar = (prova) => {
    if (apresentado || este.readyState !== 1) return;
    apresentado = true;
    este.send(JSON.stringify({ t: 'ola', perfil, ...prova }));
  };
  este.onopen = () => { if (!sala.fixo) setTimeout(() => apresentar({}), 3000); };
  este.onmessage = async (e) => {
    if (este !== ws) return;
    const m = JSON.parse(e.data);
    if (m.t !== 'desafio') return tratar(m);
    if (sala.anfitriao) return apresentar({});
    const r = await api('provar', { anfitriao: sala.fixo || m.anfitriao, sala: sala.codigo, desafio: m.desafio }).catch(() => ({}));
    apresentar({ pub: r.pub, ass: r.ass });
  };
  este.onclose = (e) => {
    if (este !== ws) return;   // conexão antiga, já substituída
    for (const id of [...pares.keys()]) fecharPar(id);
    meuId = null;
    pedidosAdm = []; renderPedidos();
    renderPessoas();
    if (saindo) return;
    if (e.code === 4404 && !jaConectou) return voltarInicio(e.reason[0].toUpperCase() + e.reason.slice(1) + '.');
    if (e.code === 1001) return voltarInicio('A sala foi fechada.');
    if (e.code === 1008 && e.reason && e.reason !== 'recusado') return voltarInicio('Você saiu desta sala: ' + e.reason + '.');
    tentativas++;
    if (!jaConectou && tentativas >= 6)
      return voltarInicio(sala.fixo ? 'Não consegui entrar na sala agora. Tente de novo daqui a pouco.'
        : 'Não encontrei a sala. Confira o código (o endereço muda cada vez que quem hospeda abre o programa).');
    if (jaConectou && tentativas >= 30) return voltarInicio('A conexão com a sala caiu.');
    if (jaConectou) toast('Conexão com a sala caiu, reconectando…');
    setTimeout(conectar, 2000);
  };
}

function mostrarEspera(txt) {
  $('#espera-aprovacao').textContent = txt;
  $('#espera-aprovacao').hidden = !txt;
  if (txt || sala?.anfitriao === false) for (const b of ['#btn-compartilhar', '#btn-musica']) $(b).disabled = !!txt || (b === '#btn-compartilhar' && !podeCompartilhar());
}

// ---------------- quem pode entrar (quem hospeda e os adms da sala) ----------------

async function mudarAcesso(acao, dados) {
  const r = await api('acesso', { acao, ...dados }).catch(() => ({ erro: 'o programa não respondeu' }));
  if (r.erro) toast('Não deu certo: ' + r.erro + '.');
  else { pedidosMeus = r.pedidos; renderPedidos(); }
  return r;
}
function confirmarAcesso(acao, nome, nomeSala) {
  return confirm(acao === 'bloquear'
    ? `Bloquear ${nome} em “${nomeSala}”? A pessoa sai agora e não consegue mais pedir para entrar.`
    : `Remover ${nome} de “${nomeSala}”? A pessoa sai agora e precisa da sua aprovação para voltar.`);
}
let pedidosVistos = '';
let pedidosMeus = [];          // das salas deste PC
let pedidosAdm = [];           // da sala de um amigo em que eu sou adm
function renderPedidos() {
  const lista = [...pedidosMeus, ...pedidosAdm.map((p) => ({ ...p, comoAdm: true }))];
  const chave = JSON.stringify(lista.map((p) => [p.sala, p.chave, p.id, p.nome]));
  if (chave === pedidosVistos) return;   // não recria os botões embaixo do mouse
  pedidosVistos = chave;
  const box = $('#pedidos');
  box.replaceChildren();
  box.hidden = !lista.length;
  for (const p of lista) {
    const c = el('div', 'pedido');
    const quem = el('div', 'quem'), txt = el('div');
    txt.append(el('b', '', `${p.nome} quer entrar`), el('p', '', `Sala “${p.nomeSala}”. Aceite só se souber quem é: qualquer um pode usar esse nome.`));
    quem.append(avatar(p, 40), txt);
    const bs = el('div', 'linha-botoes');
    const opcoes = [['aceitar', 'Aceitar', 'primario'], ['recusar', 'Recusar', 'fantasma']];
    if (!p.comoAdm) opcoes.push(['bloquear', 'Bloquear', 'fantasma perigo']);
    for (const [acao, rot, cls] of opcoes) {
      const b = el('button', cls, rot); b.type = 'button'; b.dataset.acao = acao;
      b.onclick = () => p.comoAdm ? enviar({ t: 'decidir', acao, pedido: p.id }) : mudarAcesso(acao, { sala: p.sala, chave: p.chave });
      bs.appendChild(b);
    }
    c.append(quem, bs);
    box.appendChild(c);
  }
  if (lista.length) { const t = document.title.replace(/^● /, ''); document.title = '● ' + t; }
  else document.title = document.title.replace(/^● /, '');
}
async function verPedidos() {
  const r = await api('acesso').catch(() => null);
  if (r && r.pedidos) { pedidosMeus = r.pedidos; renderPedidos(); }
}
async function abrirAcesso(s) {
  $('#acesso-sala').textContent = s.nome;
  const desenhar = (r) => {
    const ul = $('#lista-acesso');
    ul.replaceChildren();
    const lista = (r.pessoas || []).filter((p) => p.sala === s.codigo);
    $('#sem-acesso').hidden = lista.length > 0;
    for (const p of lista) {
      const li = el('li'), info = el('div', 'sala-info');
      info.append(el('b', '', p.nome), el('span', '', p.estado === 'bloqueado' ? 'bloqueado' : (p.adm ? 'adm · aceita pedidos' : 'pode entrar') + (p.por ? ` · aceito por ${p.por}` : '')));
      li.appendChild(info);
      const acoes = p.estado === 'bloqueado' ? [['desbloquear', 'Desbloquear', 'fantasma']] : [...(s.permanente ? [p.adm ? ['tirar-adm', 'Tirar adm', 'fantasma'] : ['dar-adm', 'Dar adm', 'fantasma']] : []),
        ['remover', 'Remover', 'fantasma'], ['bloquear', 'Bloquear', 'fantasma perigo']];
      for (const [acao, rot, cls] of acoes) {
        const b = el('button', cls, rot); b.type = 'button'; b.dataset.acao = acao;
        b.onclick = async () => {
          if ((acao === 'remover' || acao === 'bloquear') && !confirmarAcesso(acao, p.nome, s.nome)) return;
          const n = await mudarAcesso(acao, { sala: s.codigo, chave: p.chave });
          if (!n.erro) desenhar(n);
        };
        li.appendChild(b);
      }
      ul.appendChild(li);
    }
  };
  desenhar(await api('acesso').catch(() => ({})));
  if (!$('#dlg-acesso').open) $('#dlg-acesso').showModal();
}

function tratar(m) {
  switch (m.t) {
    case 'esperando':
      tentativas = 0; toastEl.hidden = true;
      $('#sala-nome').textContent = m.nome || 'Sala';
      mostrarEspera('Pedido enviado. Esperando quem hospeda ou um adm aceitar a sua entrada…');
      break;
    case 'bemvindo':
      mostrarEspera('');
      meuId = m.id; jaConectou = true; tentativas = 0; toastEl.hidden = true;
      if (m.sala) { sala.nome = m.sala.nome; sala.permanente = m.sala.permanente;
        if (!sala.anfitriao && m.sala.codigoFixo) {
          const c = lerCodigo(m.sala.codigoFixo);
          if (c && c.fixo) { sala.fixo = c.fixo; sala.texto = c.texto; sala.url = c.url; trocarEntradaPorFixa(c.texto, c.codigo); }
        }
        sessionStorage.setItem('gt-sala', JSON.stringify(sala)); renderCabecalhoSala(); }
      sala.adm = !!m.sala?.adm;
      for (const p of m.pares) { criarPar(p.id, p.perfil, p.estado); pares.get(p.id).adm = !!p.adm; }
      $('#chat-lista').replaceChildren();
      for (const c of m.chat || []) mostrarChat(c, false);
      enviarEstado();
      renderPessoas();
      break;
    case 'entrou':
      criarPar(m.id, m.perfil, null);
      pares.get(m.id).adm = !!m.adm;
      toast(`${m.perfil.nome} entrou na sala`);
      renderPessoas();
      break;
    case 'saiu': {
      const p = pares.get(m.id);
      if (p) toast(`${p.perfil.nome} saiu`);
      fecharPar(m.id);
      renderPessoas();
      break;
    }
    case 'estado': {
      const p = pares.get(m.de);
      if (!p) break;
      p.estado = m.dados;
      const telas = Array.isArray(m.dados?.telas) ? m.dados.telas : null;
      for (const sid of [...p.tiles.keys()]) {
        if (telas && !telas.some((t) => t.sid === sid)) removerTile(p, sid);
        else atualizarTile(p, sid);
      }
      renderOcultas();
      renderPessoas();
      break;
    }
    case 'perfil': {
      if (m.de === meuId) break;
      const p = pares.get(m.de);
      if (!p) break;
      p.perfil = m.perfil;
      for (const sid of p.tiles.keys()) atualizarTile(p, sid);
      renderPessoas();
      break;
    }
    case 'adm':
      if (m.id === meuId) {
        sala.adm = m.adm;
        if (!m.adm) { pedidosAdm = []; renderPedidos(); }
        toast(m.adm ? 'Você agora é adm: os pedidos para entrar na sala aparecem aqui para você aceitar.' : 'Você não é mais adm desta sala.', 7000);
      } else if (pares.has(m.id)) pares.get(m.id).adm = m.adm;
      renderPessoas();
      break;
    case 'pedidos':
      pedidosAdm = m.pedidos || []; renderPedidos();
      break;
    case 'aviso':
      toast(m.msg[0].toUpperCase() + m.msg.slice(1) + '.');
      break;
    case 'chat':
      mostrarChat(m.msg, true);
      break;
    case 'sinal':
      aoSinal(m.de, m.dados);
      break;
    case 'erro':
      saindo = true;
      voltarInicio(m.msg[0].toUpperCase() + m.msg.slice(1) + (/[.)]$/.test(m.msg) ? '' : '.'));
      break;
  }
}

// ---------------- conexões P2P ----------------

// Opus em estéreo e com taxa alta (o padrão do WebRTC é mono, ruim para música).
function opusEstereo(sdp) {
  const m = sdp.match(/a=rtpmap:(\d+) opus\/48000\/2/i);
  if (!m) return sdp;
  return sdp.replace(new RegExp(`a=fmtp:${m[1]} ([^\\r\\n]*)`), (linha, prm) =>
    /stereo=1/.test(prm) ? linha : `a=fmtp:${m[1]} ${prm};stereo=1;sprop-stereo=1;maxaveragebitrate=256000`);
}

function criarPar(id, pf, estado) {
  if (pares.has(id)) return;
  const pc = new RTCPeerConnection(cfgRTC);
  const p = { id, perfil: pf, estado, pc, polite: meuId > id, fazendoOferta: false, ignorarOferta: false,
              senders: new Map(), tiles: new Map() };
  pares.set(id, p);

  pc.onnegotiationneeded = async () => {
    try {
      p.fazendoOferta = true;
      const oferta = await pc.createOffer();
      if (pc.signalingState !== 'stable') return;
      await pc.setLocalDescription({ type: 'offer', sdp: opusEstereo(oferta.sdp) });
      enviar({ t: 'sinal', para: id, dados: { desc: pc.localDescription } });
    } catch (e) { console.error('oferta', e); }
    finally { p.fazendoOferta = false; }
  };
  pc.onicecandidate = ({ candidate }) => { if (candidate) enviar({ t: 'sinal', para: id, dados: { cand: candidate } }); };
  pc.ontrack = ({ track, streams }) => mostrarRemoto(p, streams[0], track);
  pc.onconnectionstatechange = () => {
    if (pc.connectionState === 'failed') pc.restartIce();
    renderPessoas();
  };
  for (const e of envios.values()) adicionarEnvioAoPar(p, e);
}

async function aoSinal(de, { desc, cand } = {}) {
  const p = pares.get(de);
  if (!p) return;
  const pc = p.pc;
  try {
    if (desc) {
      const colisao = desc.type === 'offer' && (p.fazendoOferta || pc.signalingState !== 'stable');
      p.ignorarOferta = !p.polite && colisao;
      if (p.ignorarOferta) return;
      await pc.setRemoteDescription(desc);
      if (desc.type === 'offer') {
        const resp = await pc.createAnswer();
        await pc.setLocalDescription({ type: 'answer', sdp: opusEstereo(resp.sdp) });
        enviar({ t: 'sinal', para: de, dados: { desc: pc.localDescription } });
      }
      for (const e of envios.values()) aplicarBitrate(p, e);
    } else if (cand) {
      try { await pc.addIceCandidate(cand); }
      catch (e) { if (!p.ignorarOferta) throw e; }
    }
  } catch (e) { console.error('sinal', e); }
}

function fecharPar(id) {
  const p = pares.get(id);
  if (!p) return;
  for (const sid of [...p.tiles.keys()]) removerTile(p, sid);
  try { p.pc.close(); } catch {}
  pares.delete(id);
}

// ---------------- áudio (som de um app, do PC inteiro ou nenhum) ----------------
// Todo envio tem uma faixa de som vinda de um nó do grafo de áudio. Trocar o
// app de origem é só religar o grafo: a faixa WebRTC continua a mesma.

function audio() {
  if (!ctxAudio) ctxAudio = new AudioContext({ sampleRate: 48000, latencyHint: 'interactive' });
  if (ctxAudio.state === 'suspended') ctxAudio.resume().catch(() => {});
  return ctxAudio;
}
function garantirWorklet() {
  if (!workletPronto) workletPronto = audio().audioWorklet.addModule('pcm-worklet.js');
  return workletPronto;
}

async function atualizarApps(mostrar) {
  const r = await api('audio/apps').catch(() => ({}));
  appsCache = r.apps || [];
  estadoApp.audioDisponivel = !!r.disponivel;
  if (mostrar) {
    preencherSomTela();
    renderApps();
    for (const e of envios.values()) if (e.seletor) preencherSelectSom(e.seletor, e.somValor, { pc: e.tipo !== 'musica' && estadoApp.sistema !== 'windows' });
  }
  if (r.erro) console.warn('apps de áudio:', r.erro);
  return appsCache;
}

function nomeDoSom(valor) {
  if (!valor) return '';
  if (valor === 'pc') return 'som do PC inteiro';
  const a = appsCache.find((x) => x.id === valor);
  return a ? a.nome : valor.replace(/^app:/, '').replace(/^pid:/, 'programa ');
}

function preencherSelectSom(sel, atual, { auto = false, pc = true } = {}) {
  sel.replaceChildren();
  const opc = (v, t) => { const o = el('option', '', t); o.value = v; sel.appendChild(o); return o; };
  if (auto) opc('auto', 'Automático: só o som do programa da janela');
  opc('', 'Sem som');
  const ids = new Set();
  if (estadoApp.audioDisponivel !== false) {
    for (const a of appsCache) {
      ids.add(a.id);
      opc(a.id, `${a.tocando ? '● ' : ''}Só o ${a.nome}${a.detalhe ? ' — ' + a.detalhe : ''}`);
    }
  }
  if (atual && atual.startsWith('app:') || atual && atual.startsWith('pid:')) {
    if (!ids.has(atual)) opc(atual, 'Só o ' + nomeDoSom(atual));
  }
  if (pc) opc('pc', 'Som do PC inteiro (tudo que toca)');
  sel.value = atual ?? '';
  if (sel.value !== (atual ?? '')) sel.value = '';
}

// Linux, "som do PC inteiro": usa o "Monitor de …" da saída de som.
async function faixaMonitor() {
  const tmp = await navigator.mediaDevices.getUserMedia({ audio: true });
  tmp.getTracks().forEach((t) => t.stop());
  const devs = (await navigator.mediaDevices.enumerateDevices()).filter((d) => d.kind === 'audioinput');
  const mon = devs.find((d) => /monitor/i.test(d.label));
  if (!mon) throw new Error('não achei o “Monitor de …” da saída de som');
  const s = await navigator.mediaDevices.getUserMedia({ audio: {
    deviceId: { exact: mon.deviceId }, echoCancellation: false, noiseSuppression: false, autoGainControl: false, channelCount: 2 } });
  return s.getAudioTracks()[0];
}

function desligarSom(e) {
  if (e.fonte) { try { e.fonte.fechar(); } catch {} }
  e.fonte = null;
}

// ligarSom liga a origem escolhida na faixa de som do envio.
async function ligarSom(e, valor, faixaSistema) {
  desligarSom(e);
  e.somValor = valor || '';
  e.somNome = nomeDoSom(valor);
  if (!valor) return;
  const ctx = audio();
  if (valor === 'pc') {
    const track = faixaSistema || await faixaMonitor();
    const src = ctx.createMediaStreamSource(new MediaStream([track]));
    src.connect(e.destino);
    e.fonte = { fechar() { src.disconnect(); track.stop(); } };
    return;
  }
  await garantirWorklet();
  const no = new AudioWorkletNode(ctx, 'fonte-pcm', { numberOfInputs: 0, numberOfOutputs: 1, outputChannelCount: [2] });
  no.connect(e.destino);
  const sock = new WebSocket(`ws://${location.host}/pcm?t=${encodeURIComponent(TOKEN)}&id=${encodeURIComponent(valor)}`);
  sock.binaryType = 'arraybuffer';
  const f = { fechado: false, recebeu: 0, fechar() { f.fechado = true; try { sock.close(); } catch {} no.disconnect(); } };
  sock.onmessage = (m) => { f.recebeu++; no.port.postMessage(m.data, [m.data]); };
  sock.onclose = () => {
    if (f.fechado || e.fonte !== f) return;
    toast(`O som de ${e.somNome} parou de chegar${f.recebeu ? '' : ' (não consegui capturar esse programa)'}.`, 6000);
  };
  e.fonte = f;
}

// Windows: descobre o programa dono da janela escolhida (o Chromium põe o
// identificador da janela, HWND, no rótulo/deviceId da faixa: "window:123:0").
async function somDaJanela(v) {
  if (estadoApp.sistema !== 'windows') return '';
  const st = v.getSettings ? v.getSettings() : {};
  if (st.displaySurface && st.displaySurface !== 'window') return '';
  const m = `${v.label} ${st.deviceId || ''}`.match(/window:(\d+)/);
  if (!m) return null;
  const r = await api('audio/janela?hwnd=' + m[1]).catch(() => ({}));
  return r.id || null;
}

// ---------------- enviar (telas, janelas, música) ----------------

function criarEnvio(tipo, video, rotulo, q, modo, codec) {
  const ctx = audio();
  const destino = ctx.createMediaStreamDestination();
  destino.channelCount = 2;
  const faixas = [video, destino.stream.getAudioTracks()[0]].filter(Boolean);
  const stream = new MediaStream(faixas);
  return { sid: stream.id, tipo, rotulo, stream, video, destino, q, qualidade: '', modo, codec, fonte: null, somValor: '', somNome: '' };
}

function proximoRotulo(base) {
  const usados = new Set([...envios.values()].map((e) => e.rotulo));
  if (!usados.has(base)) return base;
  for (let i = 2; ; i++) if (!usados.has(`${base} ${i}`)) return `${base} ${i}`;
}

function abrirDialogo(dlg) {
  return new Promise((ok) => {
    dlg.returnValue = '';
    dlg.addEventListener('close', () => ok(dlg.returnValue === 'ok'), { once: true });
    dlg.showModal();
  });
}

function preencherSomTela() {
  const win = estadoApp.sistema === 'windows';
  const lembrado = localStorage.getItem('gt-som') ?? (win ? 'auto' : '');
  preencherSelectSom($('#som-tela'), lembrado, { auto: win, pc: true });
  $('#dica-som').textContent = estadoApp.audioDisponivel === false
    ? 'Este PC não permite pegar o som de um programa só (precisa do PipeWire no Linux ou do Windows 10 versão 2004 ou mais novo).'
    : win ? 'Automático: se você escolher uma janela, vai só o som do programa dela. Na tela inteira não existe “um programa”: escolha o app aqui ou o som do PC inteiro.'
      : 'No Linux o seletor do KDE não diz de qual programa é a janela, então escolha aqui o app cujo som vai junto (● = tocando agora). Dá para trocar depois em “Você está enviando”.';
}

async function compartilharTela() {
  if (envios.size >= MAX_ENVIOS) { toast(`Dá para enviar até ${MAX_ENVIOS} coisas ao mesmo tempo. Pare uma antes.`); return; }
  audio();
  await atualizarApps(false);
  preencherSomTela();
  if (!(await abrirDialogo($('#dlg-tela')))) return;
  const qn = $('#qualidade').value, q = QUALIDADES[qn], modo = $('#modo').value, som = $('#som-tela').value;
  localStorage.setItem('gt-som', som);
  let tela;
  try {
    tela = await navigator.mediaDevices.getDisplayMedia({
      video: { width: { max: q.w }, height: { max: q.h }, frameRate: { ideal: q.fps, max: q.fps } },
      audio: som === 'pc' ? { echoCancellation: false, noiseSuppression: false, autoGainControl: false } : false,
      systemAudio: som === 'pc' ? 'include' : 'exclude', selfBrowserSurface: 'exclude', surfaceSwitching: 'include',
    });
  } catch (e) {
    if (e.name !== 'NotAllowedError') toast('Não foi possível capturar a tela: ' + e.message, 6000);
    return;
  }
  const v = tela.getVideoTracks()[0];
  v.contentHint = modo;
  const st = v.getSettings ? v.getSettings() : {};
  const tipoSup = { monitor: 'Tela inteira', window: 'Janela', browser: 'Aba' }[st.displaySurface] || 'Tela';
  const humano = v.label && !/^(screen|window|web-contents|pipewire)[:\s]/i.test(v.label) && v.label.length < 60 ? v.label : '';
  const e = criarEnvio('tela', v, proximoRotulo(humano || tipoSup), q, modo, $('#codec').value);
  e.qualidade = qn;

  let valor = som, sistema = tela.getAudioTracks()[0] || null;
  if (som === 'auto') {
    valor = await somDaJanela(v);
    if (valor === null) { valor = ''; toast('Não consegui descobrir o programa da janela. Escolha o som em “Você está enviando”.', 7000); }
    else if (!valor && st.displaySurface === 'monitor') toast('Tela inteira: escolha em “Você está enviando” o app cujo som vai junto.', 7000);
  }
  if (som === 'pc' && !sistema && estadoApp.sistema === 'windows') {
    valor = ''; toast('O Windows só manda o som do PC inteiro quando você compartilha a tela inteira.', 7000);
  }
  try { await ligarSom(e, valor, sistema); }
  catch (err) { toast('Som não ligado: ' + err.message, 6000); e.somValor = ''; e.somNome = ''; }
  v.onended = () => pararEnvio(e.sid);
  publicarEnvio(e);
}

async function tocarMusica() {
  if (envios.size >= MAX_ENVIOS) { toast(`Dá para enviar até ${MAX_ENVIOS} coisas ao mesmo tempo. Pare uma antes.`); return; }
  audio();
  const dlg = $('#dlg-musica');
  $('#btn-tocar').disabled = true;
  const promessa = abrirDialogo(dlg);
  await atualizarApps(false);
  renderApps();
  if (!(await promessa)) return;
  const escolhido = $('#lista-apps input:checked')?.value;
  if (!escolhido) return;
  const app = appsCache.find((a) => a.id === escolhido);
  const e = criarEnvio('musica', null, proximoRotulo('Música'), null, null, null);
  try { await ligarSom(e, escolhido); }
  catch (err) { toast('Não consegui pegar o som: ' + err.message, 6000); return; }
  e.somNome = app ? app.nome : nomeDoSom(escolhido);
  publicarEnvio(e);
  toast(`Tocando o som do ${e.somNome} na sala.`);
}

function renderApps() {
  const ul = $('#lista-apps');
  const atual = $('#lista-apps input:checked')?.value;
  ul.replaceChildren();
  const apps = estadoApp.audioDisponivel === false ? [] : appsCache;
  $('#apps-vazio').hidden = apps.length > 0;
  $('#apps-vazio').textContent = estadoApp.audioDisponivel === false
    ? 'Este PC não permite pegar o som de um programa só (precisa do PipeWire no Linux ou do Windows 10 versão 2004 ou mais novo).'
    : 'Nenhum app tocando som agora. Dê play na música e clique em Atualizar.';
  for (const a of apps) {
    const li = el('li'), lb = el('label');
    const r = el('input'); r.type = 'radio'; r.name = 'app-musica'; r.value = a.id;
    r.checked = a.id === atual || (!atual && a.tocando && apps.filter((x) => x.tocando).length === 1);
    r.onchange = () => ($('#btn-tocar').disabled = false);
    const ic = el('span'); ic.innerHTML = icone(a.tocando ? 'volume-2' : 'music');
    const txt = el('span', 'app-txt');
    txt.append(el('span', 'app-nome', a.nome), el('span', 'app-det', a.tocando ? (a.detalhe ? 'tocando · ' + a.detalhe : 'tocando agora') : (a.detalhe || 'parado')));
    lb.append(r, ic, txt); li.appendChild(lb); ul.appendChild(li);
  }
  $('#btn-tocar').disabled = !$('#lista-apps input:checked');
}

function publicarEnvio(e) {
  envios.set(e.sid, e);
  for (const p of pares.values()) adicionarEnvioAoPar(p, e);
  renderMeus();
  enviarEstado();
  renderPessoas();
}

function enviarEstado() {
  enviar({ t: 'estado', dados: { telas: [...envios.values()].map((e) => ({ sid: e.sid, tipo: e.tipo, rotulo: e.rotulo, som: e.somNome, oculta: !!e.oculta })) } });
}

function pararEnvio(sid, avisar = true) {
  const e = envios.get(sid);
  if (!e) return;
  for (const p of pares.values()) {
    for (const s of p.senders.get(sid) || []) { try { p.pc.removeTrack(s); } catch {} }
    p.senders.delete(sid);
  }
  desligarSom(e);
  e.stream.getTracks().forEach((t) => t.stop());
  try { e.destino.disconnect(); } catch {}
  envios.delete(sid);
  atualizarPrevia();
  if (avisar) { renderMeus(); enviarEstado(); renderPessoas(); }
}

function adicionarEnvioAoPar(p, e) {
  const lista = [];
  for (const track of e.stream.getTracks()) {
    const s = p.pc.addTrack(track, e.stream);
    s.gnVideo = track.kind === 'video';
    lista.push(s);
    if (s.gnVideo) {
      preferirCodec(p.pc, s, e.codec);
      if (e.oculta) s.replaceTrack(null).catch(() => {});   // tela oculta: quem entra agora não vê a imagem
    }
  }
  p.senders.set(e.sid, lista);
  aplicarBitrate(p, e);
}

function preferirCodec(pc, sender, codec) {
  const tr = pc.getTransceivers().find((t) => t.sender === sender);
  if (!tr || !tr.setCodecPreferences || !RTCRtpReceiver.getCapabilities) return;
  const alvo = { h264: 'video/H264', vp8: 'video/VP8', vp9: 'video/VP9', av1: 'video/AV1' }[codec || 'h264'];
  const cods = RTCRtpReceiver.getCapabilities('video').codecs;
  const pri = cods.filter((c) => c.mimeType === alvo);
  if (!pri.length) return;
  try { tr.setCodecPreferences([...pri, ...cods.filter((c) => c.mimeType !== alvo)]); } catch (err) { console.warn(err); }
}

async function aplicarBitrate(p, e) {
  for (const s of p.senders.get(e.sid) || []) {
    if (!s.track) continue;
    try {
      const prm = s.getParameters();
      if (!prm.encodings || !prm.encodings.length) prm.encodings = [{}];
      if (s.track.kind === 'audio') {
        prm.encodings[0].maxBitrate = e.tipo === 'musica' ? 192000 : 128000;
      } else {
        prm.encodings[0].maxBitrate = e.q.kbps * 1000;
        prm.encodings[0].maxFramerate = e.q.fps;
        prm.degradationPreference = e.modo === 'detail' ? 'maintain-resolution' : 'maintain-framerate';
      }
      await s.setParameters(prm);
    } catch {
      try {
        const prm = s.getParameters();
        if (prm.encodings?.length && s.track.kind === 'video') { prm.encodings[0].maxBitrate = e.q.kbps * 1000; await s.setParameters(prm); }
      } catch {}
    }
  }
}

async function mudarQualidade(e, qn) {
  e.qualidade = qn; e.q = QUALIDADES[qn];
  try { await e.video.applyConstraints({ width: { max: e.q.w }, height: { max: e.q.h }, frameRate: { ideal: e.q.fps, max: e.q.fps } }); } catch {}
  for (const p of pares.values()) aplicarBitrate(p, e);
}

// Ocultar a minha tela para a sala, sem parar o envio nem sair: a imagem
// deixa de ir (replaceTrack(null), sem renegociar) e os outros veem um aviso.
// O som continua (dá para tirar no seletor de som).
async function ocultarMeu(e, ocultar) {
  if (!e.video) return;
  e.oculta = ocultar;
  for (const p of pares.values()) {
    for (const s of p.senders.get(e.sid) || []) {
      if (s.gnVideo) { try { await s.replaceTrack(ocultar ? null : e.video); } catch (err) { console.warn(err); } }
    }
    if (!ocultar) aplicarBitrate(p, e);
  }
  renderMeus(); enviarEstado(); renderPessoas();
  toast(ocultar ? `“${e.rotulo}” está oculta: a sala vê um aviso no lugar da imagem.` : `“${e.rotulo}” voltou a aparecer para a sala.`);
}

// prévia da própria tela: a pessoa vê o que está enviando (só para ela, não vai para a sala)
function atualizarPrevia() {
  const previa = $('#minha-previa'), v = previa.querySelector('video');
  const e = [...envios.values()].find((x) => x.video);
  if (!e) { previa.hidden = true; v.srcObject = null; atualizarVazio(); return; }
  if (!v.srcObject || v.srcObject.getVideoTracks()[0] !== e.video) v.srcObject = new MediaStream([e.video]);
  previa.hidden = false;
  atualizarVazio();
}

function renderMeus() {
  const ul = $('#meus');
  ul.replaceChildren();
  $('#meus-box').hidden = envios.size === 0;
  atualizarPrevia();
  for (const e of envios.values()) {
    const li = el('li');
    li.classList.toggle('oculta', !!e.oculta);
    const topo = el('div', 'meu-topo');
    const ic = el('span'); ic.innerHTML = icone(e.tipo === 'musica' ? 'music' : 'monitor-up');
    const parar = botao('circle-stop', 'Parar de enviar', 'fantasma icone-so perigo');
    parar.onclick = () => pararEnvio(e.sid);
    topo.append(ic, el('span', 'rot', e.rotulo), e.oculta ? el('span', 'selo', 'oculta') : el('span', 'selo vivo', 'ao vivo'));
    if (e.video) {
      const ocultar = botao(e.oculta ? 'eye' : 'eye-off', e.oculta ? 'Mostrar de novo para a sala' : 'Ocultar da sala (sem parar)', 'fantasma icone-so b-ocultar-meu');
      ocultar.setAttribute('aria-pressed', String(!!e.oculta));
      ocultar.onclick = () => ocultarMeu(e, !e.oculta);
      topo.appendChild(ocultar);
    }
    topo.appendChild(parar);
    li.appendChild(topo);
    if (e.video) {
      const quadro = el('div', 'meu-quadro');
      const v = el('video'); v.muted = true; v.autoplay = true; v.playsInline = true;
      v.srcObject = new MediaStream([e.video]);
      quadro.appendChild(v);
      if (e.oculta) {
        const capa = el('div', 'meu-capa');
        capa.innerHTML = icone('eye-off');
        capa.appendChild(el('span', '', 'Oculta para a sala'));
        quadro.appendChild(capa);
      }
      li.appendChild(quadro);
      const q = el('select'); q.title = 'Qualidade';
      for (const [k, txt] of [['720p30', '720p · 30'], ['1080p30', '1080p · 30'], ['1080p60', '1080p · 60'], ['1440p60', '1440p · 60']]) {
        const o = el('option', '', txt); o.value = k; q.appendChild(o);
      }
      q.value = e.qualidade || '1080p30';
      q.onchange = () => mudarQualidade(e, q.value);
      li.appendChild(q);
    }
    const sel = el('select'); sel.title = 'Som que vai junto';
    e.seletor = sel;
    // no Windows o "PC inteiro" só existe ao escolher a tela; no Linux vem do monitor de som
    preencherSelectSom(sel, e.somValor, { pc: e.tipo !== 'musica' && estadoApp.sistema !== 'windows' });
    sel.onfocus = () => atualizarApps(false).then(() => preencherSelectSom(sel, e.somValor, { pc: e.tipo !== 'musica' && estadoApp.sistema !== 'windows' }));
    sel.onchange = async () => {
      try { await ligarSom(e, sel.value); }
      catch (err) { toast('Som não ligado: ' + err.message, 6000); e.somValor = ''; e.somNome = ''; sel.value = ''; }
      enviarEstado();
    };
    li.appendChild(sel);
    ul.appendChild(li);
  }
  const b = $('#btn-compartilhar');
  b.lastChild.textContent = envios.size ? ' Compartilhar outra' : ' Compartilhar tela';
}

// ---------------- receber ----------------

function infoTela(p, sid) {
  return (Array.isArray(p.estado?.telas) ? p.estado.telas : []).find((t) => t.sid === sid) || {};
}

function mostrarRemoto(p, stream, track) {
  if (!stream) { stream = new MediaStream([track]); }
  const sid = stream.id;
  let t = p.tiles.get(sid);
  if (!t) t = criarTile(p, sid);
  t.stream = stream;
  const v = t.el.querySelector('video');
  if (v.srcObject !== stream) v.srcObject = stream;
  stream.onremovetrack = () => { if (!stream.getTracks().length) removerTile(p, sid); else atualizarTile(p, sid); };
  stream.onaddtrack = () => atualizarTile(p, sid);
  atualizarTile(p, sid);
  renderOcultas();
  v.play().catch(() => {
    v.muted = true; v.play().catch(() => {});
    atualizarTile(p, sid);
    t.el.querySelector('.barra').classList.add('fixa');
    toast('Clique no botão de som da tela de ' + p.perfil.nome + ' para ouvir.');
  });
}

function criarTile(p, sid) {
  const div = el('div', 'tile');
  div.dataset.sid = sid;
  div.innerHTML = `<video autoplay playsinline></video>
    <div class="disco" hidden>${icone('music')}<b class="disco-rot"></b><span class="disco-som"></span></div>
    <div class="capa-oculta" hidden>${icone('eye-off')}<b class="capa-rot"></b><span>A imagem volta quando a pessoa mostrar de novo.</span></div>
    <div class="barra"><span class="quem"></span><span class="stats"></span></div>`;
  const v = div.querySelector('video');
  const barra = div.querySelector('.barra');
  const mudo = botao('volume-2', 'Silenciar esta tela', 'b-mudo');
  const vol = el('input'); vol.type = 'range'; vol.min = 0; vol.max = 1; vol.step = 0.05; vol.value = 1; vol.title = 'Volume';
  const ocultar = botao('eye-off', 'Ocultar esta tela (só para você)', 'b-ocultar');
  const foco = botao('scan', 'Destacar', 'b-foco');
  const maxi = botao('maximize', 'Maximizar nesta janela (Esc volta)', 'b-maxi');
  maxi.onclick = () => toggleMaxi(div);
  barra.append(mudo, vol, ocultar, foco, maxi);
  mudo.onclick = () => { v.muted = !v.muted; barra.classList.remove('fixa'); atualizarTile(p, sid); };
  vol.oninput = () => { v.volume = +vol.value; v.muted = +vol.value === 0; atualizarTile(p, sid); };
  ocultar.onclick = () => ocultarTela(p, sid, true);
  v.ondblclick = () => toggleMaxi(div);
  div.querySelector('.capa-oculta').ondblclick = () => toggleMaxi(div);
  foco.onclick = () => {
    const telas = $('#telas');
    const focado = div.classList.toggle('focado');
    telas.querySelectorAll('.tile').forEach((o) => o !== div && o.classList.remove('focado'));
    telas.classList.toggle('foco', focado);
  };
  $('#telas').appendChild(div);
  const t = { el: div, stream: null, statsAnt: null, escondida: false, mudoAntes: false };
  p.tiles.set(sid, t);
  atualizarVazio();
  return t;
}

function atualizarTile(p, sid) {
  const t = p.tiles.get(sid);
  if (!t) return;
  const info = infoTela(p, sid);
  const musica = info.tipo === 'musica' || (t.stream && !t.stream.getVideoTracks().length);
  t.el.classList.toggle('musica', musica);
  t.el.querySelector('.disco').hidden = !musica;
  t.el.querySelector('video').hidden = musica;
  t.el.querySelector('.b-foco').hidden = musica;
  t.el.querySelector('.b-maxi').hidden = musica;
  // quem envia ocultou a imagem desta tela (o som continua)
  const pausada = !!info.oculta && !musica;
  t.el.classList.toggle('pausada', pausada);
  t.el.querySelector('.capa-oculta').hidden = !pausada;
  t.el.querySelector('.capa-rot').textContent = `${p.perfil.nome} ocultou esta tela`;
  aplicarOculta(p, sid, t);
  const rot = info.rotulo || (musica ? 'Música' : 'Tela');
  const quem = t.el.querySelector('.quem');
  quem.replaceChildren(avatar(p.perfil, 20), el('span', '', `${p.perfil.nome} · ${rot}`));
  t.el.querySelector('.disco-rot').textContent = `${p.perfil.nome} está tocando música`;
  t.el.querySelector('.disco-som').textContent = info.som ? 'som do ' + info.som : '';
  const v = t.el.querySelector('video'), b = t.el.querySelector('.b-mudo');
  b.innerHTML = icone(v.muted ? 'volume-x' : 'volume-2');
  b.classList.toggle('mudo', v.muted);
  b.title = v.muted ? 'Ativar o som desta tela' : 'Silenciar esta tela';
  b.setAttribute('aria-label', b.title);
  b.setAttribute('aria-pressed', String(v.muted));
}

// ---------------- maximizar dentro do app ----------------
// Não usa a tela cheia do sistema: aumenta a tela (ou a prévia) para ocupar a
// janela inteira do Go Nate. Funciona mesmo enquanto você está compartilhando.
function toggleMaxi(el) {
  if (!el) return;
  const ja = el.classList.contains('maxi');
  document.querySelectorAll('.maxi').forEach((x) => x.classList.remove('maxi'));
  document.body.classList.toggle('com-maxi', !ja);
  if (!ja) el.classList.add('maxi');
}

// ---------------- tela cheia ----------------
// A página pede a tela cheia de um elemento (uma tela recebida, ou a janela
// toda com F11) e a janela nativa acompanha: no Linux a janela Qt reage ao
// pedido; no Windows a página avisa o programa (goNateTelaCheia) para a
// janela cobrir o monitor. Clicar de novo, Esc ou F11 saem.
async function telaCheia(alvo) {
  const atual = document.fullscreenElement;
  try {
    if (atual === alvo) { await document.exitFullscreen(); return; }
    if (atual) {
      // troca de uma tela para outra: espera a janela terminar de sair da tela cheia
      // antes de pedir a próxima, senão ela entende que ainda está cheia e não entra
      await document.exitFullscreen();
      await new Promise((r) => setTimeout(r, 400));
    }
    await alvo.requestFullscreen({ navigationUI: 'hide' });
  } catch (e) {
    if (document.fullscreenElement !== alvo) toast('Não consegui mudar a tela cheia: ' + e.message);
  }
}
function sairTelaCheia() {
  if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
}
document.addEventListener('fullscreenchange', () => {
  const fs = document.fullscreenElement;
  try { if (typeof window.goNateTelaCheia === 'function') window.goNateTelaCheia(!!fs); } catch {}
  document.body.classList.toggle('em-tela-cheia', !!fs);
  // o aviso (toast) precisa ficar dentro do elemento em tela cheia para aparecer
  (fs && fs !== document.documentElement ? fs : document.body).appendChild(toastEl);
});
document.addEventListener('fullscreenerror', () => toast('O sistema não deixou entrar em tela cheia.'));

function removerTile(p, sid) {
  const t = p.tiles.get(sid);
  if (!t) return;
  if (t.el.contains(toastEl)) document.body.appendChild(toastEl);
  if (document.fullscreenElement === t.el) sairTelaCheia();
  if (t.el.classList.contains('focado')) $('#telas').classList.remove('foco');
  t.el.remove();
  p.tiles.delete(sid);
  ocultos.telas.delete(sid);
  salvarOcultos();
  atualizarVazio();
  renderOcultas();
}

// ---------------- ocultar telas (só no meu PC) ----------------
// Esconde a tela de alguém sem sair da sala: some da grade, o som dela fica
// mudo e ela aparece na faixa "Ocultas para você" com o botão Mostrar.
// Dá para ocultar uma tela só ou todas as de uma pessoa (lista "Na sala").

function carregarOcultos() {
  let o = {};
  try { o = JSON.parse(sessionStorage.getItem('gt-ocultos') || '{}') || {}; } catch {}
  return { telas: new Set(o.telas || []), pessoas: new Set(o.pessoas || []) };
}
function salvarOcultos() {
  sessionStorage.setItem('gt-ocultos', JSON.stringify({ telas: [...ocultos.telas], pessoas: [...ocultos.pessoas] }));
}
function telaOculta(p, sid) { return ocultos.telas.has(sid) || ocultos.pessoas.has(p.perfil.uid); }

function aplicarOculta(p, sid, t) {
  const oculta = telaOculta(p, sid);
  const v = t.el.querySelector('video');
  t.el.classList.toggle('oculta', oculta);
  if (oculta && !t.escondida) {
    t.escondida = true;
    t.mudoAntes = v.muted;
    v.muted = true;
    if (document.fullscreenElement === t.el) sairTelaCheia();
    if (t.el.classList.contains('focado')) { t.el.classList.remove('focado'); $('#telas').classList.remove('foco'); }
  } else if (!oculta && t.escondida) {
    t.escondida = false;
    v.muted = t.mudoAntes;
    v.play().catch(() => {});
  }
  const b = t.el.querySelector('.b-mudo');
  if (b) { b.innerHTML = icone(v.muted ? 'volume-x' : 'volume-2'); b.classList.toggle('mudo', v.muted); }
}

function ocultarTela(p, sid, ocultar) {
  if (ocultar) ocultos.telas.add(sid);
  else { ocultos.telas.delete(sid); ocultos.pessoas.delete(p.perfil.uid); }
  salvarOcultos();
  atualizarTile(p, sid);
  atualizarVazio(); renderOcultas(); renderPessoas();
  if (ocultar) toast(`Tela de ${p.perfil.nome} oculta só para você. Para ver de novo: “Mostrar”, acima das telas.`);
}

function ocultarPessoa(p, ocultar) {
  if (ocultar) ocultos.pessoas.add(p.perfil.uid);
  else {
    ocultos.pessoas.delete(p.perfil.uid);
    for (const sid of p.tiles.keys()) ocultos.telas.delete(sid);
  }
  salvarOcultos();
  for (const sid of p.tiles.keys()) atualizarTile(p, sid);
  atualizarVazio(); renderOcultas(); renderPessoas();
}

function renderOcultas() {
  const ul = $('#lista-ocultas');
  ul.replaceChildren();
  for (const p of pares.values()) {
    if (!p.tiles.size) continue;
    const mostrar = (txt, fn) => {
      const li = el('li');
      li.append(avatar(p.perfil, 18), el('span', '', txt));
      const b = el('button', 'fantasma', 'Mostrar'); b.type = 'button';
      b.innerHTML = icone('eye') + ' Mostrar';
      b.onclick = fn;
      li.appendChild(b);
      ul.appendChild(li);
    };
    if (ocultos.pessoas.has(p.perfil.uid)) {
      mostrar(`Telas de ${p.perfil.nome}${p.tiles.size > 1 ? ` (${p.tiles.size})` : ''}`, () => ocultarPessoa(p, false));
      continue;
    }
    for (const sid of p.tiles.keys()) {
      if (!ocultos.telas.has(sid)) continue;
      const info = infoTela(p, sid);
      mostrar(`${p.perfil.nome} · ${info.rotulo || 'Tela'}`, () => ocultarTela(p, sid, false));
    }
  }
  $('#ocultas').hidden = !ul.children.length;
}

function atualizarVazio() {
  const todas = document.querySelectorAll('#telas .tile').length;
  const visiveis = document.querySelectorAll('#telas .tile:not(.oculta)').length;
  $('#vazio').hidden = visiveis > 0 || envios.size > 0;
  const tudoOculto = todas > 0 && visiveis === 0;
  $('#vazio-titulo').textContent = tudoOculto ? 'Todas as telas estão ocultas para você.' : 'Ninguém está compartilhando ainda.';
  $('#vazio-dica').innerHTML = tudoOculto ? 'Clique em <b>Mostrar</b> na faixa acima para ver de novo.'
    : 'Copie o código da sala, mande para os amigos e clique em <b>Compartilhar tela</b>.';
}

// estatísticas de recepção (resolução, fps, taxa) de cada tela
setInterval(async () => {
  for (const p of pares.values()) {
    if (!p.tiles.size) continue;
    let st;
    try { st = await p.pc.getStats(); } catch { continue; }
    for (const t of p.tiles.values()) {
      const vid = t.stream?.getVideoTracks()[0];
      const alvo = t.el.querySelector('.stats');
      if (!vid) { alvo.textContent = ''; continue; }
      st.forEach((r) => {
        if (r.type !== 'inbound-rtp' || r.kind !== 'video' || (r.trackIdentifier && r.trackIdentifier !== vid.id)) return;
        let kbps = '';
        if (t.statsAnt) kbps = (((r.bytesReceived - t.statsAnt.b) * 8) / (r.timestamp - t.statsAnt.ts)).toFixed(0);
        t.statsAnt = { b: r.bytesReceived, ts: r.timestamp };
        const fps = r.framesPerSecond ? Math.round(r.framesPerSecond) : '?';
        alvo.textContent = r.frameWidth ? `${r.frameWidth}×${r.frameHeight} · ${fps} fps${kbps ? ' · ' + (kbps / 1000).toFixed(1) + ' Mbps' : ''}` : 'conectando…';
      });
    }
  }
}, 2000);

// ---------------- pessoas ----------------

function renderPessoas() {
  const ul = $('#pessoas');
  ul.replaceChildren();
  const linha = (pf, txtSt, cls, extra) => {
    const li = el('li');
    li.append(avatar(pf, 28), el('span', 'nome', pf.nome + (extra || '')));
    if (txtSt) li.appendChild(el('span', 'st ' + (cls || ''), txtSt));
    ul.appendChild(li);
    return li;
  };
  const meus = envios.size;
  const meusOcultos = [...envios.values()].filter((e) => e.oculta).length;
  linha(perfil, meuId == null ? 'conectando…' : meus ? (meusOcultos === meus ? 'oculta' : `● ao vivo${meus > 1 ? ' ×' + meus : ''}`) : '', meusOcultos === meus ? '' : 'ok', (sala?.adm ? ' (você, adm)' : ' (você)'));
  const nomes = { new: 'aguardando', connecting: 'conectando…', connected: 'conectado', disconnected: 'instável', failed: 'falhou (rede)', closed: '' };
  for (const p of pares.values()) {
    const cs = p.pc.connectionState;
    const n = Array.isArray(p.estado?.telas) ? p.estado.telas.length : 0;
    const txt = n && cs === 'connected' ? `● ao vivo${n > 1 ? ' ×' + n : ''}` : cs === 'new' ? '' : nomes[cs] || cs;
    const li = linha(p.perfil, txt, cs === 'connected' ? 'ok' : cs === 'failed' ? 'ruim' : '', p.adm && !sala?.anfitriao ? ' (adm)' : '');
    if (sala?.anfitriao && sala.permanente) {
      const b = botao('shield', p.adm ? `Tirar o adm de ${p.perfil.nome}` : `Dar adm a ${p.perfil.nome} (aceita quem quer entrar)`, 'fantasma icone-so b-acesso');
      b.dataset.acao = p.adm ? 'tirar-adm' : 'dar-adm';
      b.setAttribute('aria-pressed', String(!!p.adm));
      b.classList.toggle('ativo', !!p.adm);
      b.onclick = () => mudarAcesso(p.adm ? 'tirar-adm' : 'dar-adm', { sala: sala.codigo, id: p.id });
      li.appendChild(b);
    }
    if (sala?.anfitriao) {
      for (const [acao, ic, rot] of [['remover', 'user-minus', 'Remover'], ['bloquear', 'ban', 'Bloquear']]) {
        const b = botao(ic, `${rot} ${p.perfil.nome}`, 'fantasma icone-so perigo b-acesso');
        b.dataset.acao = acao;
        b.onclick = () => { if (confirmarAcesso(acao, p.perfil.nome, sala.nome)) mudarAcesso(acao, { sala: sala.codigo, id: p.id }); };
        li.appendChild(b);
      }
    }
    if (cs === 'failed') li.title = 'A conexão direta falhou (NAT/firewall). Um servidor TURN resolve — veja o README.';
    if (p.tiles.size) {
      const oculto = ocultos.pessoas.has(p.perfil.uid);
      const b = botao(oculto ? 'eye' : 'eye-off', oculto ? `Mostrar as telas de ${p.perfil.nome}` : `Ocultar as telas de ${p.perfil.nome} (só para você)`, 'fantasma icone-so b-ocultar-pessoa');
      b.setAttribute('aria-pressed', String(oculto));
      b.classList.toggle('ativo', oculto);
      b.onclick = () => ocultarPessoa(p, !oculto);
      li.appendChild(b);
    }
  }
}

// ---------------- configurações ----------------

let cfgAtual = null;
async function abrirConfig() {
  const dlg = $('#dlg-config');
  await carregarConfig();
  renderVersaoConfig(estadoApp.atualizacao);
  api('atualizacao').then((r) => { if (r.estado) renderAtualizacao(r); }).catch(() => {});
  if (!dlg.open) dlg.showModal();
}

$('#cfg-tema').onchange = (e) => mudarTema(e.target.value);   // natal.js

async function carregarConfig() {
  $('#cfg-tema').value = temaAtual();
  const r = await api('config').catch(() => ({}));
  if (!r.metodos) { $('#cfg-captura-dica').textContent = 'Não consegui ler as configurações.'; return; }
  cfgAtual = r;
  $('#cfg-manter').checked = !r.fecharTudo;
  const sel = $('#cfg-captura');
  sel.replaceChildren();
  for (const m of r.metodos) {
    const o = el('option', '', m.nome + (m.id === r.capturaEmUso ? ' (em uso agora)' : ''));
    o.value = m.id; sel.appendChild(o);
  }
  sel.value = r.captura;
  const dica = () => { $('#cfg-captura-dica').textContent = r.metodos.find((m) => m.id === sel.value)?.descricao || ''; };
  dica();
  $('#cfg-reabrir').hidden = !r.precisaReabrir;
  sel.onchange = async () => {
    dica();
    const res = await api('config', { captura: sel.value }).catch((e) => ({ erro: e.message }));
    if (res.erro) { toast('Não consegui salvar: ' + res.erro); return; }
    cfgAtual = res;
    $('#cfg-reabrir').hidden = !res.precisaReabrir;
    toast(res.precisaReabrir ? 'Método de captura salvo. Vale quando o Go Nate abrir de novo.' : 'Método de captura salvo.');
  };
}

async function reabrirPrograma() {
  if ((envios.size || pares.size) && !confirm('O Go Nate vai fechar e abrir de novo. Você sai da sala e o que estiver enviando para. Reabrir agora?')) return;
  saindo = true;
  $('#btn-reabrir').disabled = true;
  toast('Reabrindo o Go Nate…', 10000);
  await api('reiniciar', {}).catch(() => {});
}

// ---------------- atualização automática ----------------
// O programa confere o latest.json da última release do GitHub ao abrir (em
// segundo plano). Havendo versão nova, aparece o aviso com "Atualizar agora".

function esperar(ms) { return new Promise((ok) => setTimeout(ok, ms)); }

async function acompanharAtualizacao() {
  for (let i = 0; i < 20; i++) {
    const r = await api('atualizacao').catch(() => null);
    if (r && r.estado && r.estado !== 'verificando') { renderAtualizacao(r); return; }
    await esperar(3000);
  }
}

function renderVersaoConfig(r) {
  const atual = r?.atual || estadoApp.versao || '';
  const txt = !r ? `Você está na versão ${atual}.`
    : r.estado === 'verificando' ? `Versão ${atual}. Procurando atualização…`
    : r.estado === 'desligada' ? `Versão ${atual}. Atualização automática desligada.`
    : r.nova && r.estado !== 'pronta' ? `Versão ${atual}. A versão ${r.nova.versao} já está disponível.`
    : r.estado === 'pronta' ? `Atualizado. Abrindo a versão nova…`
    : `Versão ${atual}: é a mais nova.`;
  $('#cfg-versao').textContent = txt;
  $('#btn-cfg-atualizar').hidden = !(r?.nova && (r.estado === 'disponivel' || r.estado === 'erro'));
}

function renderAtualizacao(r) {
  estadoApp.atualizacao = r;
  renderVersaoConfig(r);
  const box = $('#aviso-atualizacao');
  const st = $('#aa-estado'), btn = $('#aa-atualizar');
  if (!r.nova || r.estado === 'nenhuma' || r.estado === 'desligada') { box.hidden = true; return; }
  const adiado = sessionStorage.getItem('gt-adiar') === r.nova.versao;
  $('#aa-titulo').textContent = `Versão ${r.nova.versao} do Go Nate disponível`;
  $('#aa-notas').textContent = r.nova.notas || `Você está na ${r.atual}.`;
  st.hidden = true; st.classList.remove('erro');
  btn.disabled = false; $('#aa-depois').hidden = false;
  if (r.estado === 'baixando') {
    st.hidden = false; st.textContent = 'Baixando e conferindo a versão nova…';
    btn.disabled = true; $('#aa-depois').hidden = true;
  } else if (r.estado === 'pronta') {
    st.hidden = false; st.textContent = 'Pronto! Abrindo a versão nova…';
    btn.disabled = true; $('#aa-depois').hidden = true;
  } else if (r.estado === 'erro') {
    st.hidden = false; st.classList.add('erro');
    st.textContent = 'Não deu para atualizar: ' + (r.erro || 'erro desconhecido') + '. Nada foi trocado.';
    btn.lastChild.textContent = ' Tentar de novo';
  } else btn.lastChild.textContent = ' Atualizar agora';
  box.hidden = adiado && r.estado === 'disponivel';
}

async function procurarAtualizacao() {
  const b = $('#btn-procurar-atualizacao');
  b.disabled = true;
  $('#cfg-versao').textContent = 'Procurando atualização…';
  const r = await api('verificar', {}).catch(() => null);
  b.disabled = false;
  if (!r || !r.estado) { $('#cfg-versao').textContent = 'Não consegui procurar agora.'; return; }
  sessionStorage.removeItem('gt-adiar');
  renderAtualizacao(r);
  if (!r.nova) toast('Você já está na versão mais nova (ou sem internet agora).');
}

async function atualizarAgora() {
  const nova = estadoApp.atualizacao?.nova?.versao || '';
  const naSala = !$('#sala').hidden && (envios.size || pares.size);
  if (naSala && !confirm(`Atualizar para a versão ${nova}? O Go Nate baixa a versão nova, fecha e abre de novo sozinho (uns segundos). Você sai da sala e o que estiver enviando para.`)) return;
  renderAtualizacao({ ...(estadoApp.atualizacao || {}), estado: 'baixando' });
  $('#btn-cfg-atualizar').disabled = true;
  const r = await api('atualizar', {}).catch((e) => ({ erro: 'sem resposta do programa (' + e.message + ')' }));
  $('#btn-cfg-atualizar').disabled = false;
  if (r.erro) {
    renderAtualizacao({ ...(estadoApp.atualizacao || {}), estado: 'erro', erro: r.erro });
    return;
  }
  saindo = true;
  for (const sid of [...envios.keys()]) pararEnvio(sid, false);
  renderAtualizacao({ ...(estadoApp.atualizacao || {}), estado: 'pronta' });
}

// ---------------- chat ----------------

function abrirChat(abrir) {
  $('#chat').hidden = !abrir;
  if (abrir) {
    chatNovas = 0; $('#chat-novas').hidden = true;
    $('#chat-texto').focus();
    const l = $('#chat-lista'); l.scrollTop = l.scrollHeight;
  }
}

function perfilDe(uid, padrao) {
  if (uid === perfil.uid) return perfil;
  for (const p of pares.values()) if (p.perfil.uid === uid) return p.perfil;
  return padrao;
}

function mostrarChat(m, nova) {
  const lista = $('#chat-lista');
  const noFim = lista.scrollHeight - lista.scrollTop - lista.clientHeight < 40;
  const li = el('li');
  const pf = perfilDe(m.uid, { nome: m.nome, cor: m.cor });
  const corpo = el('div', 'corpo');
  const cab = el('div', 'cab');
  const nome = el('b', '', m.uid === perfil.uid ? 'Você' : m.nome); nome.style.color = m.cor;
  const t = el('time', '', hora(m.hora)); t.dateTime = new Date(m.hora).toISOString();
  cab.append(nome, t);
  corpo.append(cab, el('div', 'txt', m.texto));
  li.append(avatar(pf, 28), corpo);
  lista.appendChild(li);
  if (noFim || m.uid === perfil.uid) lista.scrollTop = lista.scrollHeight;
  if (nova && m.uid !== perfil.uid && $('#chat').hidden) {
    chatNovas++;
    const c = $('#chat-novas'); c.hidden = false; c.textContent = chatNovas > 9 ? '9+' : chatNovas;
    toast(`${m.nome}: ${m.texto.slice(0, 90)}`);
  }
}

window.addEventListener('beforeunload', () => { saindo = true; });
// atalhos: F11 = tela cheia da janela inteira (ou sai da tela cheia); Esc sai
document.addEventListener('keydown', (e) => {
  if (e.key === 'F11') {
    e.preventDefault();
    if (document.fullscreenElement) sairTelaCheia(); else telaCheia(document.documentElement);
  } else if (e.key === 'Escape') {
    if (document.fullscreenElement) sairTelaCheia();
    else if (document.querySelector('.maxi')) toggleMaxi(document.querySelector('.maxi'));
  }
});
// para os testes automáticos
window.__gt = { pares, envios, ligarSom, criarEnvio, publicarEnvio, pararEnvio, atualizarApps, get meuId() { return meuId; } };
iniciar();
