// Tema de Natal. Carrega no <head>, antes de desenhar, para não piscar o clássico.
'use strict';
const CHAVE_TEMA = 'gt-tema';
function temaAtual() { return localStorage.getItem(CHAVE_TEMA) === 'classico' ? 'classico' : 'natal'; }
function mudarTema(t) {
  localStorage.setItem(CHAVE_TEMA, t);
  document.documentElement.dataset.tema = temaAtual();
}
document.documentElement.dataset.tema = temaAtual();

// Neve da tela inicial. A janela do Linux desenha pelo processador, então: poucos
// flocos, 24 quadros por segundo e parada na sala, sem foco ou com "menos movimento".
document.addEventListener('DOMContentLoaded', () => {
  const tela = document.getElementById('neve'), inicio = document.getElementById('inicio');
  const ctx = tela.getContext('2d');
  const calmo = matchMedia('(prefers-reduced-motion: reduce)');
  const novo = (y) => ({ x: Math.random() * innerWidth, y, r: 1 + Math.random() * 2.2, v: 14 + Math.random() * 26, f: Math.random() * 6.3 });
  let flocos = [], antes = 0;
  const medir = () => {
    tela.width = innerWidth; tela.height = innerHeight;
    flocos = Array.from({ length: Math.min(60, Math.round(innerWidth / 24)) }, () => novo(Math.random() * innerHeight));
    desenhar(0);
  };
  function desenhar(dt) {
    ctx.clearRect(0, 0, tela.width, tela.height);
    ctx.fillStyle = '#eef6f2';
    for (const k of flocos) {
      k.y += k.v * dt; k.f += dt;
      k.x += Math.sin(k.f) * 8 * dt;
      if (k.y > tela.height + 4) Object.assign(k, novo(-4));
      ctx.globalAlpha = 0.25 + k.r / 6;
      ctx.beginPath(); ctx.arc(k.x, k.y, k.r, 0, 6.3); ctx.fill();
    }
  }
  const pode = () => temaAtual() === 'natal' && !inicio.hidden && !document.hidden && document.hasFocus() && !calmo.matches;
  setInterval(() => {
    if (!pode()) { antes = 0; return; }
    const agora = performance.now();
    desenhar(antes ? Math.min(0.1, (agora - antes) / 1000) : 0);
    antes = agora;
  }, 1000 / 24);
  const foco = () => document.documentElement.toggleAttribute('data-parado', !document.hasFocus());
  addEventListener('focus', foco); addEventListener('blur', foco); foco();
  addEventListener('resize', medir);
  medir();
});
