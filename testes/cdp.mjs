// Mini cliente CDP (o Playwright não conecta no Qt WebEngine).
// Uso: const pg = await paginaCDP(9444); await pg.avaliar('1+1');
export async function paginaCDP(porta, filtro = () => true) {
  let alvos = [];
  for (let i = 0; i < 40; i++) {
    try { alvos = (await (await fetch(`http://127.0.0.1:${porta}/json/list`)).json()).filter((t) => t.type === 'page' && filtro(t)); } catch {}
    if (alvos.length) break;
    await new Promise((r) => setTimeout(r, 250));
  }
  if (!alvos.length) throw new Error('nenhuma página no CDP ' + porta);
  const ws = new WebSocket(alvos[0].webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.onopen = r; ws.onerror = j; });
  let id = 0; const pend = new Map(); const ouvintes = [];
  ws.onmessage = (e) => {
    const m = JSON.parse(e.data);
    if (m.id && pend.has(m.id)) { pend.get(m.id)(m); pend.delete(m.id); }
    else ouvintes.forEach((f) => f(m));
  };
  const enviar = (method, params = {}) => new Promise((r) => { const i = ++id; pend.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });
  const avaliar = async (expr) => {
    const m = await enviar('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true, userGesture: true });
    if (m.result?.exceptionDetails) throw new Error(m.result.exceptionDetails.exception?.description || m.result.exceptionDetails.text);
    return m.result?.result?.value;
  };
  const esperar = async (expr, ms = 20000) => {
    const fim = Date.now() + ms;
    while (Date.now() < fim) { try { const v = await avaliar(expr); if (v) return v; } catch {} await new Promise((r) => setTimeout(r, 300)); }
    return null;
  };
  await enviar('Runtime.enable');
  return { enviar, avaliar, esperar, ouvir: (f) => ouvintes.push(f), fechar: () => ws.close() };
}
