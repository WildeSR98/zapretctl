package winws

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// LogHostCommand — служебная команда zapretctl: процесс, который держит
// псевдоконсоль движка и пишет его вывод в лог, пока движок работает.
// Движок собран в cygwin: когда stdout — файл или канал, вывод буферизуется
// целиком и лог остаётся пустым. В псевдоконсоли stdout — терминал, и вывод
// идёт построчно.
const LogHostCommand = "loghost"

// HostErrorPrefix — с него служебный процесс начинает строку с причиной
// неудачного запуска движка (иначе первой строкой идёт PID движка).
const HostErrorPrefix = "ERR "

const (
	consoleCols = 400 // широкая консоль, чтобы строки движка не переносились
	consoleRows = 50
)

var (
	kernel32                              = windows.NewLazySystemDLL("kernel32.dll")
	procCreatePseudoConsole               = kernel32.NewProc("CreatePseudoConsole")
	procClosePseudoConsole                = kernel32.NewProc("ClosePseudoConsole")
	procInitializeProcThreadAttributeList = kernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute         = kernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttributeList     = kernel32.NewProc("DeleteProcThreadAttributeList")
	procCreateProcessW                    = kernel32.NewProc("CreateProcessW")

	procThreadAttributePseudoConsole = uintptr(0x00020016)
)

// LogHost запускает движок с аргументами args в псевдоконсоли и пишет его
// вывод в logPath, пока движок работает. Первой строкой в stdout сообщает
// родительскому процессу PID движка либо ERR с причиной отказа.
func LogHost(logPath, engine string, args []string) error {
	e, err := startConsoleEngine(logPath, engine, args)
	if err != nil {
		return err
	}
	fmt.Printf("PID %d\n", e.processID)
	e.wait()
	return nil
}

// hostedEngine — запущенный движок, которым управляет процесс-хозяин.
type hostedEngine interface {
	pid() uint32
	done() <-chan struct{} // закрыт, когда движок завершился
	wait()                 // дождаться завершения и освободить ресурсы
	stop()                 // завершить движок и освободить ресурсы
}

// consoleEngine — движок в псевдоконсоли: вывод дописывается в лог.
type consoleEngine struct {
	pc        *pseudoConsole
	log       *os.File
	processID uint32
	exited    chan struct{} // закрыт, когда процесс движка завершился
	pumped    chan struct{} // закрыт, когда вывод дочитан
}

// startConsoleEngine запускает exe с аргументами args в псевдоконсоли.
func startConsoleEngine(logPath, exe string, args []string) (*consoleEngine, error) {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	pc, err := newPseudoConsole()
	if err != nil {
		logFile.Close()
		return nil, err
	}
	if err := pc.start(commandLine(exe, args), filepath.Dir(exe)); err != nil {
		pc.close()
		logFile.Close()
		return nil, err
	}
	processID, err := windows.GetProcessId(pc.process)
	if err != nil {
		pc.close()
		logFile.Close()
		return nil, err
	}
	e := &consoleEngine{
		pc:        pc,
		log:       logFile,
		processID: processID,
		exited:    make(chan struct{}),
		pumped:    make(chan struct{}),
	}
	go func() {
		defer close(e.exited)
		_, _ = windows.WaitForSingleObject(pc.process, windows.INFINITE)
	}()
	go func() {
		defer close(e.pumped)
		pump(pc.output, logFile)
	}()
	return e, nil
}

func (e *consoleEngine) pid() uint32           { return e.processID }
func (e *consoleEngine) done() <-chan struct{} { return e.exited }

// wait дожидается завершения движка, дочитывает вывод и освобождает ресурсы.
func (e *consoleEngine) wait() {
	<-e.exited
	// conhost допишет остаток вывода и закроет канал, когда консоль закрыта.
	e.pc.shutdownConsole()
	select {
	case <-e.pumped:
	case <-time.After(5 * time.Second):
	}
	e.pc.close()
	_ = e.log.Close()
	windows.CloseHandle(e.pc.process)
}

// stop завершает движок закрытием псевдоконсоли; если он не вышел за три
// секунды — принудительно.
func (e *consoleEngine) stop() {
	// ClosePseudoConsole ждёт клиента, поэтому закрываем консоль не в горутине
	// вызывающего.
	go e.pc.shutdownConsole()
	select {
	case <-e.exited:
	case <-time.After(3 * time.Second):
		_ = windows.TerminateProcess(e.pc.process, 1)
		<-e.exited
	}
	e.wait()
}

// pump читает вывод псевдоконсоли, убирает последовательности терминала и
// дописывает текст в w, пока вывод не будет закрыт.
func pump(r io.Reader, w io.Writer) {
	filter := &vtFilter{}
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if text := filter.feed(buf[:n]); len(text) > 0 {
				_, _ = w.Write(text)
			}
		}
		if err != nil {
			return
		}
	}
}

// vtFilter убирает из потока терминала управляющие последовательности (CSI,
// OSC) и приводит переводы строки к \n.
type vtFilter struct {
	state byte // 0 — текст, 1 — после ESC, 2 — внутри CSI, 3 — внутри OSC, 4 — после ESC внутри OSC
	cr    bool // встретился \r: ждём, не \n ли за ним
	buf   []byte
}

func (f *vtFilter) feed(p []byte) []byte {
	f.buf = f.buf[:0]
	for _, c := range p {
		switch f.state {
		case 1, 4: // ESC (в состоянии 4 — внутри OSC)
			switch {
			case c == '[':
				f.state = 2
			case c == ']':
				f.state = 3
			case f.state == 4 && c == '\\':
				f.state = 0 // ST: конец OSC
			default:
				f.state = 0 // односимвольная команда: ESC 7, ESC M…
			}
			continue
		case 2: // параметры до завершающего байта 0x40–0x7E
			if c >= 0x40 && c <= 0x7E {
				f.state = 0
			}
			continue
		case 3: // до BEL или ESC \
			switch c {
			case 0x07:
				f.state = 0
			case 0x1b:
				f.state = 4
			}
			continue
		}
		switch {
		case c == 0x1b:
			f.state = 1
		case c == '\r':
			f.cr = true
		case c == '\n':
			f.cr = false // \r\n — один перевод строки
			f.buf = append(f.buf, '\n')
		case c == '\t' || c >= 0x20:
			if f.cr {
				f.cr = false
				f.buf = append(f.buf, '\n')
			}
			f.buf = append(f.buf, c)
		}
		// Остальные управляющие (BEL, BS…) пропускаем.
	}
	return f.buf
}

// commandLine собирает командную строку для CreateProcessW.
func commandLine(exe string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, syscall.EscapeArg(exe))
	for _, a := range args {
		parts = append(parts, syscall.EscapeArg(a))
	}
	return strings.Join(parts, " ")
}

// createPseudoConsole вызывает CreatePseudoConsole и возвращает HPCON. phPC
// передаётся и четвёртым аргументом (по документации), и пятым — для сборки
// с пятью параметрами (см. fiveArgABI); берётся тот, что функция заполнила.
func createPseudoConsole(size, input, output uintptr) (windows.Handle, error) {
	var primary, spare windows.Handle
	flags := uintptr(unsafe.Pointer(&primary))
	if fiveArgABI() {
		flags = 0
	}
	hr, _, _ := procCreatePseudoConsole.Call(size, input, output, flags, uintptr(unsafe.Pointer(&spare)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("CreatePseudoConsole: HRESULT 0x%08X", uint32(hr))
	}
	if primary != 0 {
		return primary, nil
	}
	return spare, nil
}

// В SDK у CreatePseudoConsole четыре параметра: (size, hInput, hOutput,
// phPC). В Windows 11 Insider 26300 (26H2) у экспорта пять: (size, hInput,
// hOutput, flags, phPC) — переходник kernelbase читает phPC из пятого слота
// стека вызывающего, а из четвёртого аргумента берёт только байт flags.
// Вызов по документации разбирает мусор из стека и падает либо портит память.
// Признак такой сборки — начало переходника: SUB RSP,38; MOV RAX,[RSP+0x60].
var fiveArgPrologue = []byte{0x48, 0x83, 0xEC, 0x38, 0x48, 0x8B, 0x44, 0x24, 0x60}

var (
	fiveArgOnce sync.Once
	fiveArg     bool
)

func fiveArgABI() bool {
	fiveArgOnce.Do(func() {
		target, ok := followJumps(procCreatePseudoConsole.Addr())
		if !ok {
			return
		}
		var prologue [9]byte
		if err := windows.ReadProcessMemory(windows.CurrentProcess(), target, &prologue[0], uintptr(len(prologue)), nil); err != nil {
			return
		}
		fiveArg = bytes.Equal(prologue[:], fiveArgPrologue)
	})
	return fiveArg
}

// followJumps идёт от экспорта по переходам E9 rel32 и FF 25 (jmp [rip+disp32])
// к телу функции.
func followJumps(addr uintptr) (uintptr, bool) {
	for range 4 {
		var head [6]byte
		if err := windows.ReadProcessMemory(windows.CurrentProcess(), addr, &head[0], uintptr(len(head)), nil); err != nil {
			return 0, false
		}
		switch {
		case head[0] == 0xE9:
			addr += 5 + uintptr(int32(binary.LittleEndian.Uint32(head[1:5])))
		case head[0] == 0xFF && head[1] == 0x25:
			slot := addr + 6 + uintptr(int32(binary.LittleEndian.Uint32(head[2:6])))
			var target uintptr
			if err := windows.ReadProcessMemory(windows.CurrentProcess(), slot, (*byte)(unsafe.Pointer(&target)), 8, nil); err != nil || target == 0 {
				return 0, false
			}
			addr = target
		default:
			return addr, true
		}
	}
	return 0, false
}

// pseudoConsole — псевдоконсоль (ConPTY) и запущенный в ней процесс.
type pseudoConsole struct {
	handle       windows.Handle
	input        windows.Handle // наш конец канала ввода
	output       *os.File       // наш конец канала вывода
	attrList     []byte
	process      windows.Handle
	shutdownOnce sync.Once
}

// STARTUPINFOEXW: к STARTUPINFOW добавлен список атрибутов.
type startupInfoEx struct {
	windows.StartupInfo
	lpAttributeList *byte
}

func newPseudoConsole() (*pseudoConsole, error) {
	if err := procCreatePseudoConsole.Find(); err != nil {
		return nil, fmt.Errorf("псевдоконсоль (ConPTY) недоступна: %w", err)
	}
	var inRead, inWrite, outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("канал ввода псевдоконсоли: %w", err)
	}
	pc := &pseudoConsole{}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		windows.CloseHandle(inRead)
		windows.CloseHandle(inWrite)
		return nil, fmt.Errorf("канал вывода псевдоконсоли: %w", err)
	}
	pc.input, pc.output = inWrite, os.NewFile(uintptr(outRead), "conpty")

	// COORD: младшие 16 бит — столбцы, старшие — строки.
	size := uintptr(uint16(consoleCols)) | uintptr(uint16(consoleRows))<<16
	var err error
	pc.handle, err = createPseudoConsole(size, uintptr(inRead), uintptr(outWrite))
	// Концы каналов, отданные conhost, больше не нужны.
	windows.CloseHandle(inRead)
	windows.CloseHandle(outWrite)
	if err != nil {
		pc.close()
		return nil, err
	}

	var attrSize uint32
	procInitializeProcThreadAttributeList.Call(0, 1, 0, uintptr(unsafe.Pointer(&attrSize)))
	pc.attrList = make([]byte, attrSize)
	if r, _, _ := procInitializeProcThreadAttributeList.Call(uintptr(unsafe.Pointer(&pc.attrList[0])), 1, 0, uintptr(unsafe.Pointer(&attrSize))); r == 0 {
		pc.close()
		return nil, fmt.Errorf("InitializeProcThreadAttributeList: не удалось создать список атрибутов")
	}
	if r, _, _ := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(&pc.attrList[0])), 0, procThreadAttributePseudoConsole,
		uintptr(pc.handle), unsafe.Sizeof(pc.handle), 0, 0,
	); r == 0 {
		pc.close()
		return nil, fmt.Errorf("UpdateProcThreadAttribute: не удалось прикрепить псевдоконсоль")
	}
	return pc, nil
}

func (pc *pseudoConsole) start(commandLine, workDir string) error {
	si := startupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.lpAttributeList = &pc.attrList[0]
	// Дескрипторы не наследуются (bInheritHandles=FALSE), а их значения
	// копируются из нашего процесса: если у нас есть консоль, клиент писал бы
	// в неё, а не в псевдоконсоль. С пустыми дескрипторами клиент получает
	// дескрипторы своей псевдоконсоли.
	si.Flags = windows.STARTF_USESTDHANDLES
	cmd, err := windows.UTF16PtrFromString(commandLine)
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return err
	}
	var pi windows.ProcessInformation
	r, _, callErr := procCreateProcessW.Call(
		0, uintptr(unsafe.Pointer(cmd)), 0, 0, 0,
		uintptr(windows.EXTENDED_STARTUPINFO_PRESENT), 0, uintptr(unsafe.Pointer(dir)),
		uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)),
	)
	if r == 0 {
		return fmt.Errorf("CreateProcessW: %w", callErr)
	}
	pc.process = pi.Process
	windows.CloseHandle(pi.Thread)
	return nil
}

// close останавливает псевдоконсоль и освобождает её ресурсы.
func (pc *pseudoConsole) close() {
	pc.shutdownConsole()
	if pc.input != 0 {
		windows.CloseHandle(pc.input)
		pc.input = 0
	}
	if pc.output != nil {
		pc.output.Close()
		pc.output = nil
	}
}

// shutdownConsole закрывает псевдоконсоль, не закрывая канал вывода: conhost
// дописывает остаток и закрывает канал, когда консоль закрыта. Процессы,
// подключённые к ней, завершаются. Повторный вызов ничего не делает.
func (pc *pseudoConsole) shutdownConsole() {
	pc.shutdownOnce.Do(func() {
		attrList, handle := pc.attrList, pc.handle
		pc.attrList, pc.handle = nil, 0
		if len(attrList) > 0 {
			procDeleteProcThreadAttributeList.Call(uintptr(unsafe.Pointer(&attrList[0])))
		}
		if handle != 0 {
			procClosePseudoConsole.Call(uintptr(handle))
		}
	})
}
