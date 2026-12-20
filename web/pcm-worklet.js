// Recebe o som de um app (PCM s16le 48 kHz estéreo, em blocos de 20 ms que a
// página repassa do WebSocket local) e toca no grafo de áudio, de onde vira
// uma faixa WebRTC. Um buffer circular pequeno absorve as variações de chegada.
'use strict';

class FontePCM extends AudioWorkletProcessor {
  constructor() {
    super();
    this.tam = 48000 * 2;                  // 1 s por canal
    this.esq = new Float32Array(this.tam);
    this.dir = new Float32Array(this.tam);
    this.ler = 0; this.escr = 0; this.qtd = 0;
    this.alvo = 48000 * 0.06;              // começa a tocar com 60 ms guardados
    this.maximo = 48000 * 0.3;             // passou de 300 ms: descarta o excesso (evita atraso crescente)
    this.tocando = false;
    this.port.onmessage = (e) => this.receber(new Int16Array(e.data));
  }
  receber(s16) {
    const n = s16.length >> 1;
    for (let i = 0; i < n; i++) {
      this.esq[this.escr] = s16[2 * i] / 32768;
      this.dir[this.escr] = s16[2 * i + 1] / 32768;
      this.escr = (this.escr + 1) % this.tam;
    }
    this.qtd += n;
    if (this.qtd > this.maximo) {
      const sobra = this.qtd - this.alvo;
      this.ler = (this.ler + sobra) % this.tam;
      this.qtd -= sobra;
    }
  }
  process(_entradas, saidas) {
    const [l, r] = saidas[0];
    const n = l.length;
    if (!this.tocando && this.qtd >= this.alvo) this.tocando = true;
    if (!this.tocando || this.qtd < n) {   // faltou som: silêncio e volta a juntar
      this.tocando = false;
      l.fill(0); if (r) r.fill(0);
      return true;
    }
    for (let i = 0; i < n; i++) {
      l[i] = this.esq[this.ler];
      if (r) r[i] = this.dir[this.ler];
      this.ler = (this.ler + 1) % this.tam;
    }
    this.qtd -= n;
    return true;
  }
}
registerProcessor('fonte-pcm', FontePCM);
