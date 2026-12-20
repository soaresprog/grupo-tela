package main

// Áudio de um app só no Windows, pela WASAPI:
//   - a lista sai das sessões de áudio dos dispositivos de saída
//     (IAudioSessionManager2), agrupadas pelo processo principal do app;
//   - a captura usa o "process loopback" (Windows 10 2004+): o Windows entrega
//     só o som daquele processo e dos filhos dele, sem misturar o resto.
// Tudo em Go puro (sem cgo): as interfaces COM são chamadas pela tabela de
// métodos (vtable), na ordem exata dos cabeçalhos do SDK. Errar a ordem = crash,
// por isso cada índice está anotado com o nome do método.

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ---------------------------------------------------------------------------
// COM "na mão"

// objCOM é um ponteiro de interface COM: o primeiro campo aponta para a vtable.
// A memória é do Windows; o Go só lê.
type objCOM struct {
	vtbl *[32]uintptr
}

// chamar invoca o método de índice "metodo" da vtable. O uintptrescapes faz os
// ponteiros convertidos na chamada ficarem no heap e vivos até o fim dela.
//
//go:uintptrescapes
func (o *objCOM) chamar(metodo int, args ...uintptr) int32 {
	todos := make([]uintptr, 0, len(args)+1)
	todos = append(todos, uintptr(unsafe.Pointer(o)))
	todos = append(todos, args...)
	r, _, _ := syscall.SyscallN(o.vtbl[metodo], todos...)
	return int32(r)
}

// IUnknown, comum a todas as interfaces
const (
	mQueryInterface = 0
	mRelease        = 2
)

func (o *objCOM) liberar() {
	if o != nil {
		o.chamar(mRelease)
	}
}

// Índices das vtables (ordem de mmdeviceapi.h, audiopolicy.h e audioclient.h).
const (
	// IMMDeviceEnumerator: 3 EnumAudioEndpoints, 4 GetDefaultAudioEndpoint,
	// 5 GetDevice, 6 RegisterEndpointNotificationCallback, 7 Unregister...
	mEnumAudioEndpoints      = 3
	mGetDefaultAudioEndpoint = 4
	// IMMDeviceCollection: 3 GetCount, 4 Item
	mColecaoGetCount = 3
	mColecaoItem     = 4
	// IMMDevice: 3 Activate, 4 OpenPropertyStore, 5 GetId, 6 GetState
	mDispositivoActivate = 3
	// IAudioSessionManager: 3 GetAudioSessionControl, 4 GetSimpleAudioVolume;
	// IAudioSessionManager2: 5 GetSessionEnumerator, 6..9 (notificações)
	mGetSessionEnumerator = 5
	// IAudioSessionEnumerator: 3 GetCount, 4 GetSession
	mSessoesGetCount   = 3
	mSessoesGetSession = 4
	// IAudioSessionControl: 3 GetState, 4 GetDisplayName, 5 SetDisplayName,
	// 6 GetIconPath, 7 SetIconPath, 8 GetGroupingParam, 9 SetGroupingParam,
	// 10 RegisterAudioSessionNotification, 11 UnregisterAudioSessionNotification;
	// IAudioSessionControl2: 12 GetSessionIdentifier,
	// 13 GetSessionInstanceIdentifier, 14 GetProcessId,
	// 15 IsSystemSoundsSession, 16 SetDuckingPreference
	mSessaoGetState              = 3
	mSessaoGetProcessId          = 14
	mSessaoIsSystemSoundsSession = 15
	// IAudioClient: 3 Initialize, 4 GetBufferSize, 5 GetStreamLatency,
	// 6 GetCurrentPadding, 7 IsFormatSupported, 8 GetMixFormat,
	// 9 GetDevicePeriod, 10 Start, 11 Stop, 12 Reset, 13 SetEventHandle,
	// 14 GetService
	mClienteInitialize     = 3
	mClienteStart          = 10
	mClienteStop           = 11
	mClienteSetEventHandle = 13
	mClienteGetService     = 14
	// IAudioCaptureClient: 3 GetBuffer, 4 ReleaseBuffer, 5 GetNextPacketSize
	mCapturaGetBuffer         = 3
	mCapturaReleaseBuffer     = 4
	mCapturaGetNextPacketSize = 5
	// IActivateAudioInterfaceAsyncOperation: 3 GetActivateResult
	mOperacaoGetActivateResult = 3
)

const (
	clsctxAll         = 0x17 // INPROC_SERVER | INPROC_HANDLER | LOCAL_SERVER | REMOTE_SERVER
	eRender           = 0
	deviceStateActive = 1
	sessaoAtiva       = 1 // AudioSessionStateActive
	sessaoExpirada    = 2 // AudioSessionStateExpired

	sOK            = 0
	eNoInterface   = 0x80004002
	ePointer       = 0x80004003
	audclntSVazio  = 0x08890001 // AUDCLNT_S_BUFFER_EMPTY
	vtBlob         = 65
	waveFormatPCM  = 1
	compartilhado  = 0 // AUDCLNT_SHAREMODE_SHARED
	flagLoopback   = 0x00020000
	flagEvento     = 0x00040000
	flagConverter  = 0x80000000 // AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM
	bufferSilencio = 0x2        // AUDCLNT_BUFFERFLAGS_SILENT

	ativacaoProcessLoopback = 1 // AUDIOCLIENT_ACTIVATION_TYPE_PROCESS_LOOPBACK
	incluirArvore           = 0 // PROCESS_LOOPBACK_MODE_INCLUDE_TARGET_PROCESS_TREE
	caminhoProcessLoopback  = `VAD\Process_Loopback`
)

// guid converte "XXXXXXXX-XXXX-XXXX-XXXX-XXXXXXXXXXXX" sem chamar o Windows.
func guid(s string) windows.GUID {
	b, err := hex.DecodeString(strings.ReplaceAll(strings.Trim(s, "{}"), "-", ""))
	if err != nil || len(b) != 16 {
		panic("GUID inválido: " + s)
	}
	return windows.GUID{
		Data1: binary.BigEndian.Uint32(b[0:4]),
		Data2: binary.BigEndian.Uint16(b[4:6]),
		Data3: binary.BigEndian.Uint16(b[6:8]),
		Data4: [8]byte(b[8:16]),
	}
}

var (
	iidIUnknown              = guid("00000000-0000-0000-C000-000000000046")
	iidIAgileObject          = guid("94ea2b94-e9cc-49e0-c0ff-ee64ca8f5b90")
	iidManipuladorAtivacao   = guid("41D949AB-9862-444A-80F6-C261334DA5EB") // IActivateAudioInterfaceCompletionHandler
	iidIAudioClient          = guid("1CB9AD4C-DBFA-4c32-B178-C2F568A703B2")
	iidIAudioCaptureClient   = guid("C8ADBD64-E71E-48a0-A4DE-185C395CD317")
	clsidMMDeviceEnumerator  = guid("BCDE0395-E52F-467C-8E3D-C4579291692E")
	iidIMMDeviceEnumerator   = guid("A95664D2-9614-4F35-A746-DE8DB63617E6")
	iidIAudioSessionManager2 = guid("77AA99A0-1BD6-484F-8BC7-2C654C9A9B6F")
	iidIAudioSessionControl2 = guid("bfb7ff88-7239-4fc9-8fa2-07c950be9c6d")
)

var (
	dllOle32     = windows.NewLazySystemDLL("ole32.dll")
	dllMmdevapi  = windows.NewLazySystemDLL("mmdevapi.dll")
	dllUser32Aud = windows.NewLazySystemDLL("user32.dll")

	procCoCreateInstance            = dllOle32.NewProc("CoCreateInstance")
	procActivateAudioInterfaceAsync = dllMmdevapi.NewProc("ActivateAudioInterfaceAsync")
	procGetWindowTextW              = dllUser32Aud.NewProc("GetWindowTextW")
	procGetWindow                   = dllUser32Aud.NewProc("GetWindow")
)

func erroHR(msg string, hr int32) error {
	return fmt.Errorf("%s (código 0x%08X)", msg, uint32(hr))
}

// iniciarCOM prepara a thread atual (já presa com LockOSThread) para COM.
// Devolve true se é preciso chamar CoUninitialize no fim.
func iniciarCOM() (bool, error) {
	err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
	if err == nil {
		return true, nil
	}
	if e, ok := err.(syscall.Errno); ok {
		switch uint32(e) {
		case uint32(windows.S_FALSE): // já estava iniciado; ainda precisa equilibrar
			return true, nil
		case uint32(windows.RPC_E_CHANGED_MODE): // thread STA de outro código; serve assim mesmo
			return false, nil
		}
	}
	return false, fmt.Errorf("não consegui iniciar o COM do Windows: %v", err)
}

// emThreadCOM roda f numa thread do sistema fixa e com COM iniciado: objetos
// COM não podem pular de thread no meio do caminho.
func emThreadCOM(f func() error) error {
	res := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		precisa, err := iniciarCOM()
		if err != nil {
			res <- err
			return
		}
		if precisa {
			defer windows.CoUninitialize()
		}
		res <- f()
	}()
	return <-res
}

// ---------------------------------------------------------------------------
// Processos e janelas

type infoProc struct {
	pai uint32
	exe string
}

// fotoProcessos: PID -> (pai, nome do executável), numa foto só.
func fotoProcessos() map[uint32]infoProc {
	procs := map[uint32]infoProc{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return procs
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		procs[e.ProcessID] = infoProc{pai: e.ParentProcessID, exe: windows.UTF16ToString(e.ExeFile[:])}
	}
	return procs
}

// raizDe sobe pelos pais enquanto o pai for o MESMO executável: o som do
// Chrome/Spotify/Discord sai de um processo filho, mas o app é o principal.
func raizDe(procs map[uint32]infoProc, pid uint32) uint32 {
	for i := 0; i < 64; i++ {
		p, ok := procs[pid]
		if !ok || p.pai == 0 || p.pai == pid {
			return pid
		}
		pai, ok := procs[p.pai]
		if !ok || !strings.EqualFold(pai.exe, p.exe) {
			return pid
		}
		pid = p.pai
	}
	return pid
}

func descendeDe(procs map[uint32]infoProc, pid, raiz uint32) bool {
	for i := 0; i < 64 && pid != 0; i++ {
		if pid == raiz {
			return true
		}
		p, ok := procs[pid]
		if !ok || p.pai == pid {
			return false
		}
		pid = p.pai
	}
	return false
}

var nomesConhecidos = map[string]string{
	"spotify.exe": "Spotify", "chrome.exe": "Google Chrome", "msedge.exe": "Microsoft Edge",
	"firefox.exe": "Firefox", "brave.exe": "Brave", "discord.exe": "Discord", "vlc.exe": "VLC",
	"opera.exe": "Opera", "vivaldi.exe": "Vivaldi", "chromium.exe": "Chromium", "wmplayer.exe": "Windows Media Player",
	"microsoft.media.player.exe": "Media Player", "applemusic.exe": "Apple Music", "itunes.exe": "iTunes",
	"deezer.exe": "Deezer", "tidal.exe": "TIDAL", "amazon music.exe": "Amazon Music", "foobar2000.exe": "foobar2000",
	"aimp.exe": "AIMP", "mpv.exe": "mpv", "mpc-hc64.exe": "MPC-HC", "mpc-hc.exe": "MPC-HC", "mpc-be64.exe": "MPC-BE",
	"potplayermini64.exe": "PotPlayer", "potplayermini.exe": "PotPlayer", "steam.exe": "Steam",
	"steamwebhelper.exe": "Steam", "ms-teams.exe": "Microsoft Teams", "teams.exe": "Microsoft Teams",
	"zoom.exe": "Zoom", "whatsapp.exe": "WhatsApp", "whatsapp.root.exe": "WhatsApp", "telegram.exe": "Telegram",
	"obs64.exe": "OBS Studio", "slack.exe": "Slack", "youtube music.exe": "YouTube Music",
}

func nomeAmigavel(procs map[uint32]infoProc, pid uint32) string {
	p, ok := procs[pid]
	if !ok || p.exe == "" {
		return "Processo " + strconv.FormatUint(uint64(pid), 10)
	}
	if n, ok := nomesConhecidos[strings.ToLower(p.exe)]; ok {
		return n
	}
	if i := strings.LastIndexByte(p.exe, '.'); i > 0 && strings.EqualFold(p.exe[i:], ".exe") {
		return p.exe[:i]
	}
	return p.exe
}

func textoJanela(h windows.HWND) string {
	buf := make([]uint16, 512)
	n, _, _ := procGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

type janelaVisivel struct {
	pid    uint32
	titulo string
}

type coletaJanelas struct{ lista []janelaVisivel }

// Callbacks criados uma vez só: o Windows tem um limite de callbacks por processo.
var cbJanelas = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(h windows.HWND, c *coletaJanelas) uintptr {
		if !windows.IsWindowVisible(h) {
			return 1
		}
		if dono, _, _ := procGetWindow.Call(uintptr(h), 4 /* GW_OWNER */); dono != 0 {
			return 1 // pop-up de outra janela, não a principal
		}
		t := textoJanela(h)
		if t == "" {
			return 1
		}
		var pid uint32
		windows.GetWindowThreadProcessId(h, &pid)
		if pid != 0 {
			c.lista = append(c.lista, janelaVisivel{pid, t})
		}
		return 1
	})
})

// titulosPorRaiz: título da janela visível mais à frente de cada app.
func titulosPorRaiz(procs map[uint32]infoProc) map[uint32]string {
	c := &coletaJanelas{}
	windows.EnumWindows(cbJanelas(), unsafe.Pointer(c))
	r := map[uint32]string{}
	for _, j := range c.lista { // EnumWindows vem na ordem da frente para trás
		raiz := raizDe(procs, j.pid)
		if _, ja := r[raiz]; !ja {
			r[raiz] = j.titulo
		}
	}
	return r
}

// limparTitulo tira o " - Google Chrome" do fim do título.
func limparTitulo(titulo, nome string) string {
	t := strings.TrimSpace(strings.ReplaceAll(titulo, "​", ""))
	if strings.EqualFold(t, nome) {
		return ""
	}
	if i := strings.LastIndex(t, " - "); i > 0 && strings.EqualFold(t[i+3:], nome) {
		t = strings.TrimSpace(t[:i])
	}
	return t
}

type coletaFilho struct {
	pidMoldura uint32
	achado     uint32
}

var cbFilhos = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(h windows.HWND, c *coletaFilho) uintptr {
		var pid uint32
		windows.GetWindowThreadProcessId(h, &pid)
		if pid != 0 && pid != c.pidMoldura {
			c.achado = pid
			return 0
		}
		return 1
	})
})

// ---------------------------------------------------------------------------
// Funções pedidas por audio.go

func audioPorAppDisponivel() bool {
	v := windows.RtlGetVersion()
	if v.MajorVersion < 10 || (v.MajorVersion == 10 && v.BuildNumber < 19041) {
		return false
	}
	return procActivateAudioInterfaceAsync.Find() == nil
}

type sessaoVista struct {
	pid   uint32
	ativa bool
}

// sessoesDeSaida lê as sessões de áudio de todas as saídas de som ativas
// (o app pode estar tocando no fone e não na caixa padrão).
func sessoesDeSaida() ([]sessaoVista, error) {
	var sessoes []sessaoVista
	err := emThreadCOM(func() error {
		var enum *objCOM
		r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
			uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&enum)))
		if int32(r) < 0 || enum == nil {
			return erroHR("não consegui abrir os dispositivos de som do Windows", int32(r))
		}
		defer enum.liberar()

		var disps []*objCOM
		var col *objCOM
		if hr := enum.chamar(mEnumAudioEndpoints, eRender, deviceStateActive, uintptr(unsafe.Pointer(&col))); hr >= 0 && col != nil {
			var n uint32
			col.chamar(mColecaoGetCount, uintptr(unsafe.Pointer(&n)))
			for i := uint32(0); i < n; i++ {
				var d *objCOM
				if hr := col.chamar(mColecaoItem, uintptr(i), uintptr(unsafe.Pointer(&d))); hr >= 0 && d != nil {
					disps = append(disps, d)
				}
			}
			col.liberar()
		} else {
			var d *objCOM
			hr := enum.chamar(mGetDefaultAudioEndpoint, eRender, 0 /* eConsole */, uintptr(unsafe.Pointer(&d)))
			if hr < 0 || d == nil {
				return erroHR("não achei nenhuma saída de som", hr)
			}
			disps = append(disps, d)
		}
		for _, d := range disps {
			sessoes = append(sessoes, sessoesDoDispositivo(d)...)
			d.liberar()
		}
		return nil
	})
	return sessoes, err
}

func sessoesDoDispositivo(d *objCOM) []sessaoVista {
	var mgr *objCOM
	if hr := d.chamar(mDispositivoActivate, uintptr(unsafe.Pointer(&iidIAudioSessionManager2)), clsctxAll, 0,
		uintptr(unsafe.Pointer(&mgr))); hr < 0 || mgr == nil {
		return nil
	}
	defer mgr.liberar()
	var lista *objCOM
	if hr := mgr.chamar(mGetSessionEnumerator, uintptr(unsafe.Pointer(&lista))); hr < 0 || lista == nil {
		return nil
	}
	defer lista.liberar()
	var n int32
	if hr := lista.chamar(mSessoesGetCount, uintptr(unsafe.Pointer(&n))); hr < 0 {
		return nil
	}
	var r []sessaoVista
	for i := int32(0); i < n; i++ {
		var ctl *objCOM
		if hr := lista.chamar(mSessoesGetSession, uintptr(i), uintptr(unsafe.Pointer(&ctl))); hr < 0 || ctl == nil {
			continue
		}
		var ctl2 *objCOM
		hr := ctl.chamar(mQueryInterface, uintptr(unsafe.Pointer(&iidIAudioSessionControl2)), uintptr(unsafe.Pointer(&ctl2)))
		ctl.liberar()
		if hr < 0 || ctl2 == nil {
			continue
		}
		if ctl2.chamar(mSessaoIsSystemSoundsSession) == sOK { // S_OK = sons do sistema
			ctl2.liberar()
			continue
		}
		var pid uint32
		var estado int32
		hrPid := ctl2.chamar(mSessaoGetProcessId, uintptr(unsafe.Pointer(&pid)))
		hrEst := ctl2.chamar(mSessaoGetState, uintptr(unsafe.Pointer(&estado)))
		ctl2.liberar()
		if hrPid < 0 || pid == 0 || hrEst < 0 || estado == sessaoExpirada {
			continue
		}
		r = append(r, sessaoVista{pid: pid, ativa: estado == sessaoAtiva})
	}
	return r
}

func listarAppsAudio(meuPID int) ([]appAudio, error) {
	sessoes, err := sessoesDeSaida()
	if err != nil {
		return []appAudio{}, err
	}
	procs := fotoProcessos()
	meu := uint32(meuPID)
	por := map[uint32]*appAudio{}
	for _, s := range sessoes {
		if _, existe := procs[s.pid]; !existe {
			continue // o processo já fechou
		}
		if descendeDe(procs, s.pid, meu) {
			continue // o próprio Go Nate (e o WebView2 dele)
		}
		raiz := raizDe(procs, s.pid)
		a := por[raiz]
		if a == nil {
			a = &appAudio{ID: "pid:" + strconv.FormatUint(uint64(raiz), 10), Nome: nomeAmigavel(procs, raiz)}
			por[raiz] = a
		}
		if s.ativa {
			a.Tocando = true
		}
	}
	lista := make([]appAudio, 0, len(por))
	if len(por) > 0 {
		titulos := titulosPorRaiz(procs)
		for raiz, a := range por {
			a.Detalhe = limparTitulo(titulos[raiz], a.Nome)
			lista = append(lista, *a)
		}
	}
	sort.Slice(lista, func(i, j int) bool {
		if lista[i].Tocando != lista[j].Tocando {
			return lista[i].Tocando
		}
		ni, nj := strings.ToLower(lista[i].Nome), strings.ToLower(lista[j].Nome)
		if ni != nj {
			return ni < nj
		}
		return lista[i].ID < lista[j].ID
	})
	return lista, nil
}

func appDaJanela(hwnd uintptr) (string, error) {
	if hwnd == 0 {
		return "", errors.New("nenhuma janela foi escolhida")
	}
	h := windows.HWND(hwnd)
	if !windows.IsWindow(h) {
		return "", errors.New("essa janela não existe mais")
	}
	var pid uint32
	if tid, _ := windows.GetWindowThreadProcessId(h, &pid); tid == 0 || pid == 0 {
		return "", errors.New("não consegui descobrir de qual programa é essa janela")
	}
	procs := fotoProcessos()
	// Apps da Loja (UWP): a janela é do ApplicationFrameHost; o app de
	// verdade é dono de uma janela filha.
	if p, ok := procs[pid]; ok && strings.EqualFold(p.exe, "ApplicationFrameHost.exe") {
		c := &coletaFilho{pidMoldura: pid}
		windows.EnumChildWindows(h, cbFilhos(), unsafe.Pointer(c))
		if c.achado != 0 {
			pid = c.achado
		}
	}
	if descendeDe(procs, pid, uint32(os.Getpid())) {
		return "", errors.New("essa janela é do próprio Go Nate")
	}
	return "pid:" + strconv.FormatUint(uint64(raizDe(procs, pid)), 10), nil
}

// ---------------------------------------------------------------------------
// Manipulador da ativação assíncrona (IActivateAudioInterfaceCompletionHandler)
// feito em Go: um objeto COM é só uma struct cujo 1º campo aponta para a vtable.

type vtblManipulador struct {
	queryInterface    uintptr
	addRef            uintptr
	release           uintptr
	activateCompleted uintptr
}

type manipuladorAtivacao struct {
	vtbl   *vtblManipulador // tem que ser o 1º campo
	refs   atomic.Int32
	evento windows.Handle // sinalizado quando a ativação termina
}

// manipuladoresVivos segura os objetos enquanto o Windows tiver referência:
// o coletor de lixo do Go não enxerga ponteiros guardados pelo Windows.
var manipuladoresVivos sync.Map

func (m *manipuladorAtivacao) soltar() uint32 {
	n := m.refs.Add(-1)
	if n == 0 {
		windows.CloseHandle(m.evento)
		manipuladoresVivos.Delete(m)
	}
	return uint32(n)
}

var vtblAtivacao = sync.OnceValue(func() *vtblManipulador {
	return &vtblManipulador{
		queryInterface: syscall.NewCallback(func(m *manipuladorAtivacao, iid *windows.GUID, saida *uintptr) uintptr {
			if saida == nil || iid == nil {
				return ePointer
			}
			// IAgileObject é obrigatório: sem ele a ativação falha
			// (E_ILLEGAL_METHOD_CALL), porque o Windows chama de outra thread.
			if *iid == iidIUnknown || *iid == iidIAgileObject || *iid == iidManipuladorAtivacao {
				m.refs.Add(1)
				*saida = uintptr(unsafe.Pointer(m))
				return sOK
			}
			*saida = 0
			return eNoInterface
		}),
		addRef: syscall.NewCallback(func(m *manipuladorAtivacao) uintptr {
			return uintptr(uint32(m.refs.Add(1)))
		}),
		release: syscall.NewCallback(func(m *manipuladorAtivacao) uintptr {
			return uintptr(m.soltar())
		}),
		activateCompleted: syscall.NewCallback(func(m *manipuladorAtivacao, op uintptr) uintptr {
			// O resultado é lido na thread da captura (GetActivateResult);
			// aqui só avisa que terminou.
			windows.SetEvent(m.evento)
			return sOK
		}),
	}
})

func novoManipulador() (*manipuladorAtivacao, error) {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	m := &manipuladorAtivacao{vtbl: vtblAtivacao(), evento: ev}
	m.refs.Store(1) // a nossa referência; sai com soltar()
	manipuladoresVivos.Store(m, struct{}{})
	return m, nil
}

// ---------------------------------------------------------------------------
// Captura (process loopback)

// AUDIOCLIENT_ACTIVATION_PARAMS { ActivationType; ProcessLoopbackParams { TargetProcessId; ProcessLoopbackMode } }
type paramsAtivacao struct {
	tipo int32
	pid  uint32
	modo int32
}

// PROPVARIANT com VT_BLOB: vt + 3 reservados (8 bytes), depois BLOB { ULONG cbSize; BYTE *pBlobData }.
// O alinhamento natural do Go dá o mesmo layout do C em 32 e 64 bits.
type propVariantBlob struct {
	vt               uint16
	res1, res2, res3 uint16
	tamanho          uint32
	dados            *byte
}

// WAVEFORMATEX (18 bytes no C; o Go só acrescenta enchimento no fim).
type waveFormatEx struct {
	formatTag      uint16
	canais         uint16
	amostrasPorSeg uint32
	bytesPorSeg    uint32
	blockAlign     uint16
	bitsPorAmostra uint16
	cbSize         uint16
}

// O process loopback não aceita GetMixFormat, então o formato é fixo: o mesmo
// que a página espera (PCM s16le 48 kHz estéreo). Global para nunca mudar de lugar.
var formatoCaptura = waveFormatEx{
	formatTag: waveFormatPCM, canais: 2, amostrasPorSeg: 48000,
	bytesPorSeg: 48000 * 4, blockAlign: 4, bitsPorAmostra: 16,
}

const (
	duracaoBuffer  = 200 * time.Millisecond
	duracaoBloco   = 20 * time.Millisecond
	maxBufferAudio = 48000 * 4 // 1 s; se a página atrasar, descarta o mais velho
)

// argInt64: REFERENCE_TIME (int64) ocupa 2 argumentos em 32 bits.
func argInt64(v int64) []uintptr {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		return []uintptr{uintptr(v)}
	}
	return []uintptr{uintptr(uint32(v)), uintptr(uint32(uint64(v) >> 32))}
}

type capturaWindows struct {
	pid      uint32
	parar    windows.Handle // evento: pede para a thread da captura terminar
	terminou chan struct{}

	mu      sync.Mutex
	cond    *sync.Cond
	dados   []byte
	ini     int
	fechada bool

	sinal sync.Once
}

func abrirCapturaApp(id string) (fonteAudio, error) {
	txt, ok := strings.CutPrefix(id, "pid:")
	n, err := strconv.ParseUint(txt, 10, 32)
	if !ok || err != nil || n == 0 {
		return nil, errors.New("aplicativo inválido")
	}
	if !audioPorAppDisponivel() {
		return nil, errors.New("capturar o som de um aplicativo só funciona no Windows 10 versão 2004 ou mais novo")
	}
	pid := uint32(n)
	if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid); err != nil {
		if err == windows.ERROR_INVALID_PARAMETER {
			return nil, errors.New("esse aplicativo já foi fechado")
		}
	} else {
		windows.CloseHandle(h)
	}
	parar, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("não consegui preparar a captura de som: %v", err)
	}
	c := &capturaWindows{pid: pid, parar: parar, terminou: make(chan struct{})}
	c.cond = sync.NewCond(&c.mu)
	pronto := make(chan error, 1)
	go c.rodar(pronto)
	select {
	case err := <-pronto:
		if err != nil {
			return nil, err
		}
		return c, nil
	case <-time.After(10 * time.Second):
		c.Close()
		return nil, errors.New("o Windows demorou demais para liberar o som do aplicativo")
	}
}

// rodar: toda a parte COM da captura fica nesta thread, do começo ao fim.
func (c *capturaWindows) rodar(pronto chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer func() {
		c.sinalizar()
		windows.CloseHandle(c.parar) // depois do sinalizar: ninguém mais usa
		close(c.terminou)
	}()
	precisa, err := iniciarCOM()
	if err != nil {
		pronto <- err
		return
	}
	if precisa {
		defer windows.CoUninitialize() // roda depois de liberar os objetos abaixo
	}
	// Criado antes do cliente para ser fechado só depois dele.
	evAudio, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		pronto <- fmt.Errorf("não consegui preparar a captura de som: %v", err)
		return
	}
	defer windows.CloseHandle(evAudio)

	cliente, err := c.iniciarCliente()
	if err != nil {
		pronto <- err
		return
	}
	defer cliente.liberar()
	if hr := cliente.chamar(mClienteSetEventHandle, uintptr(evAudio)); hr < 0 {
		pronto <- erroHR("não consegui preparar a captura de som", hr)
		return
	}
	var leitor *objCOM
	if hr := cliente.chamar(mClienteGetService, uintptr(unsafe.Pointer(&iidIAudioCaptureClient)), uintptr(unsafe.Pointer(&leitor))); hr < 0 || leitor == nil {
		pronto <- erroHR("não consegui preparar a captura de som", hr)
		return
	}
	defer leitor.liberar()
	if hr := cliente.chamar(mClienteStart); hr < 0 {
		pronto <- erroHR("não consegui começar a captura de som", hr)
		return
	}
	defer cliente.chamar(mClienteStop)
	pronto <- nil
	c.laco(leitor, evAudio)
}

// iniciarCliente ativa o process loopback e chama Initialize. Se o Windows
// recusar a conversão automática de formato, tenta de novo sem ela (com um
// cliente novo: Initialize só pode ser chamado uma vez).
func (c *capturaWindows) iniciarCliente() (*objCOM, error) {
	var ultimo error
	for _, flags := range []uint32{
		flagLoopback | flagEvento | flagConverter, // igual à amostra ApplicationLoopback da Microsoft
		flagLoopback | flagEvento,
	} {
		cliente, err := c.ativar()
		if err != nil {
			return nil, err
		}
		args := []uintptr{compartilhado, uintptr(flags)}
		args = append(args, argInt64(int64(duracaoBuffer/100))...) // REFERENCE_TIME = unidades de 100 ns
		args = append(args, argInt64(0)...)
		args = append(args, uintptr(unsafe.Pointer(&formatoCaptura)), 0)
		hr := cliente.chamar(mClienteInitialize, args...)
		if hr >= 0 {
			return cliente, nil
		}
		cliente.liberar()
		ultimo = erroHR("o Windows recusou o formato de som da captura", hr)
	}
	return nil, ultimo
}

// ativar chama ActivateAudioInterfaceAsync e espera o ActivateCompleted.
func (c *capturaWindows) ativar() (*objCOM, error) {
	m, err := novoManipulador()
	if err != nil {
		return nil, fmt.Errorf("não consegui preparar a captura de som: %v", err)
	}
	defer m.soltar()
	params := &paramsAtivacao{tipo: ativacaoProcessLoopback, pid: c.pid, modo: incluirArvore}
	pv := &propVariantBlob{vt: vtBlob, tamanho: uint32(unsafe.Sizeof(*params)), dados: (*byte)(unsafe.Pointer(params))}
	caminho, _ := windows.UTF16PtrFromString(caminhoProcessLoopback)
	var op *objCOM
	r, _, _ := procActivateAudioInterfaceAsync.Call(uintptr(unsafe.Pointer(caminho)), uintptr(unsafe.Pointer(&iidIAudioClient)),
		uintptr(unsafe.Pointer(pv)), uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(&op)))
	if int32(r) < 0 || op == nil {
		return nil, erroHR("o Windows não deixou capturar o som desse aplicativo", int32(r))
	}
	defer op.liberar()
	esperar := []windows.Handle{m.evento, c.parar}
	ev, err := windows.WaitForMultipleObjects(esperar, false, windows.INFINITE)
	// os parâmetros precisam existir até o Windows terminar de ler
	runtime.KeepAlive(params)
	runtime.KeepAlive(pv)
	runtime.KeepAlive(caminho)
	if err != nil || ev != windows.WAIT_OBJECT_0 {
		return nil, errors.New("a captura de som foi cancelada")
	}
	var hrAtivacao int32
	var unk *objCOM
	hr := op.chamar(mOperacaoGetActivateResult, uintptr(unsafe.Pointer(&hrAtivacao)), uintptr(unsafe.Pointer(&unk)))
	if hr < 0 || hrAtivacao < 0 || unk == nil {
		unk.liberar()
		if hr >= 0 {
			hr = hrAtivacao
		}
		return nil, erroHR("o Windows não deixou capturar o som desse aplicativo", hr)
	}
	var cliente *objCOM
	hr = unk.chamar(mQueryInterface, uintptr(unsafe.Pointer(&iidIAudioClient)), uintptr(unsafe.Pointer(&cliente)))
	unk.liberar()
	if hr < 0 || cliente == nil {
		return nil, erroHR("o Windows não deixou capturar o som desse aplicativo", hr)
	}
	return cliente, nil
}

// laco espera os pacotes de som. Se o app não toca nada, o Windows não manda
// pacote nenhum; aí o laço gera silêncio para a página receber blocos contínuos.
func (c *capturaWindows) laco(leitor *objCOM, evAudio windows.Handle) {
	esperar := []windows.Handle{evAudio, c.parar}
	ultimo := time.Now() // até onde o fluxo já foi preenchido (som ou silêncio)
	for {
		ev, err := windows.WaitForMultipleObjects(esperar, false, uint32(duracaoBloco/time.Millisecond))
		if err != nil || ev == windows.WAIT_OBJECT_0+1 {
			return
		}
		teve, ok := c.esvaziar(leitor) // também no timeout, caso um aviso se perca
		if !ok {
			return
		}
		agora := time.Now()
		if teve {
			ultimo = agora
			continue
		}
		atraso := agora.Sub(ultimo)
		if atraso < 2*duracaoBloco { // folga para o atraso normal entre pacotes
			continue
		}
		if atraso > time.Second { // ex.: o PC voltou da suspensão
			ultimo, atraso = agora.Add(-2*duracaoBloco), 2*duracaoBloco
		}
		n := int(atraso / duracaoBloco)
		c.escrever(nil, n*bytesBlocoAudio)
		ultimo = ultimo.Add(time.Duration(n) * duracaoBloco)
	}
}

// esvaziar lê todos os pacotes prontos. ok=false se o cliente parou de funcionar.
func (c *capturaWindows) esvaziar(leitor *objCOM) (teve, ok bool) {
	for i := 0; i < 200; i++ {
		var tam uint32
		if hr := leitor.chamar(mCapturaGetNextPacketSize, uintptr(unsafe.Pointer(&tam))); hr < 0 {
			return teve, false
		}
		if tam == 0 {
			return teve, true
		}
		var dados *byte
		var quadros, flags uint32
		hr := leitor.chamar(mCapturaGetBuffer, uintptr(unsafe.Pointer(&dados)), uintptr(unsafe.Pointer(&quadros)),
			uintptr(unsafe.Pointer(&flags)), 0, 0)
		if hr < 0 {
			return teve, false
		}
		if hr == audclntSVazio || quadros == 0 {
			return teve, true // sem pacote: não chama ReleaseBuffer
		}
		nb := int(quadros) * int(formatoCaptura.blockAlign)
		if flags&bufferSilencio != 0 || dados == nil {
			c.escrever(nil, nb)
		} else {
			c.escrever(unsafe.Slice(dados, nb), 0) // copia antes do ReleaseBuffer
		}
		leitor.chamar(mCapturaReleaseBuffer, uintptr(quadros))
		teve = true
	}
	return teve, true
}

// escrever junta som (b) ou "zeros" bytes de silêncio no buffer da página.
func (c *capturaWindows) escrever(b []byte, zeros int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fechada {
		return
	}
	if c.ini > 0 && c.ini >= len(c.dados)/2 { // reaproveita o começo do buffer
		c.dados = c.dados[:copy(c.dados, c.dados[c.ini:])]
		c.ini = 0
	}
	c.dados = append(c.dados, b...)
	c.dados = append(c.dados, make([]byte, zeros)...)
	if excesso := len(c.dados) - c.ini - maxBufferAudio; excesso > 0 {
		c.ini += (excesso + 3) &^ 3 // descarta quadros inteiros, sem desalinhar os canais
	}
	c.cond.Broadcast()
}

func (c *capturaWindows) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.ini >= len(c.dados) && !c.fechada {
		c.cond.Wait()
	}
	if c.fechada {
		return 0, io.EOF
	}
	n := copy(p, c.dados[c.ini:])
	c.ini += n
	if c.ini >= len(c.dados) {
		c.dados, c.ini = c.dados[:0], 0
	}
	return n, nil
}

// sinalizar marca como fechada e acorda o Read e a thread da captura.
func (c *capturaWindows) sinalizar() {
	c.sinal.Do(func() {
		c.mu.Lock()
		c.fechada = true
		c.cond.Broadcast()
		c.mu.Unlock()
		windows.SetEvent(c.parar)
	})
}

// Close para a captura (Stop + liberar os objetos COM, feitos na thread dela)
// e espera um pouco ela terminar. Pode ser chamado várias vezes.
func (c *capturaWindows) Close() error {
	c.sinalizar()
	select {
	case <-c.terminou:
	case <-time.After(2 * time.Second):
	}
	return nil
}
