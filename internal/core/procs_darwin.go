package core

import (
	"bytes"
	"encoding/binary"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The ps and lsof of macOS take 30 to 90 ms of CPU for a question that the
// kernel answers in one to ten, so Sunstack asks the kernel itself. Whatever
// it does not answer is asked of ps and lsof as before.

// systemTool says whether name is macOS's own program. Another one on PATH
// was put there to answer in its place, as the tests do.
func systemTool(name, path string) bool {
	p, err := exec.LookPath(name)
	return err == nil && p == path
}

// kernelPS answers ps for the columns in format, about these processes or
// about all. ok is false when ps has to be asked.
func kernelPS(format string, pids ...string) (lines []string, ok bool) {
	if !systemTool("ps", "/bin/ps") {
		return nil, false
	}
	var procs []unix.KinfoProc
	if len(pids) == 0 {
		all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
		if err != nil || len(all) == 0 {
			return nil, false
		}
		procs = all
	}
	for _, p := range pids {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		// One that is gone has no line.
		if k, err := unix.SysctlKinfoProc("kern.proc.pid", n); err == nil && int(k.Proc.P_pid) == n {
			procs = append(procs, *k)
		}
	}
	return psLines(format, procs)
}

// kernelPSOn is kernelPS about the processes of a terminal.
func kernelPSOn(tty, format string) (lines []string, ok bool) {
	var st unix.Stat_t
	if !systemTool("ps", "/bin/ps") || unix.Stat("/dev/"+tty, &st) != nil {
		return nil, false
	}
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.tty", int(st.Rdev))
	if err != nil || len(procs) == 0 {
		return nil, false
	}
	return psLines(format, procs)
}

// kernelPSTerminals is kernelPS about the processes that have a terminal: most
// have none, and the command line is what costs.
func kernelPSTerminals(format string) (lines []string, ok bool) {
	if !systemTool("ps", "/bin/ps") {
		return nil, false
	}
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil || len(procs) == 0 {
		return nil, false
	}
	return psLines(format, slices.DeleteFunc(procs, func(k unix.KinfoProc) bool { return k.Eproc.Tdev == -1 }))
}

func psLines(format string, procs []unix.KinfoProc) (lines []string, ok bool) {
	cols := strings.Split(format, ",")
	for _, c := range cols {
		switch c {
		case "pid=", "ppid=", "pgid=", "tpgid=", "tty=", "tdev=", "stat=", "lstart=", "comm=", "command=":
		default:
			return nil, false
		}
	}
	lines = make([]string, 0, len(procs))
	var b strings.Builder
	var buf []byte
	for i := range procs {
		k := &procs[i]
		b.Reset()
		for j, c := range cols {
			if j > 0 {
				b.WriteByte(' ')
			}
			switch c {
			case "pid=":
				b.WriteString(strconv.Itoa(int(k.Proc.P_pid)))
			case "ppid=":
				b.WriteString(strconv.Itoa(int(k.Eproc.Ppid)))
			case "pgid=":
				b.WriteString(strconv.Itoa(int(k.Eproc.Pgid)))
			case "tpgid=":
				b.WriteString(strconv.Itoa(int(k.Eproc.Tpgid)))
			case "tty=", "tdev=":
				b.WriteString(ttyOf(k))
			case "stat=":
				b.WriteString(statOf(k))
			case "lstart=":
				b.WriteString(time.Unix(k.Proc.P_starttime.Sec, 0).UTC().Format("Mon Jan 2 15:04:05 2006"))
			case "comm=", "command=":
				if buf == nil {
					buf = argsBuffer()
				}
				count := 0
				if c == "comm=" {
					count = 1
				}
				b.WriteString(strings.Join(strings.Fields(strings.Join(argvOf(k, buf, count), " ")), " "))
			}
		}
		lines = append(lines, b.String())
	}
	return lines, true
}

func ttyOf(k *unix.KinfoProc) string {
	if k.Eproc.Tdev == -1 {
		return "??"
	}
	dev := uint64(uint32(k.Eproc.Tdev))
	return ttyNamed(strconv.Itoa(int(unix.Major(dev))) + "/" + strconv.Itoa(int(unix.Minor(dev))))
}

// statOf is the part of ps's state that Sunstack reads: what the process does,
// and a + when it is in the foreground of its terminal.
func statOf(k *unix.KinfoProc) string {
	s := "S" // the kernel says "runs" of every live one
	switch k.Proc.P_stat {
	case stopped:
		s = "T"
	case zombie:
		s = "Z"
	}
	const controlT = 0x2 // P_CONTROLT: it has a terminal
	if k.Proc.P_flag&controlT != 0 && k.Eproc.Pgid == k.Eproc.Tpgid {
		s += "+"
	}
	return s
}

// argvOf is the command line of a process, or its first count words, at least
// its name: of a process of another user the kernel tells no more, and only
// the name's first 16 bytes.
func argvOf(k *unix.KinfoProc, buf []byte, count int) []string {
	name := unix.ByteSliceToString(k.Proc.P_comm[:])
	if k.Proc.P_stat == zombie {
		return []string{"(" + name + ")"}
	}
	if argv, _ := procArgs(int(k.Proc.P_pid), buf, count); len(argv) > 0 && argv[0] != "" {
		return argv
	}
	return []string{name}
}

// argsBuffer holds the arguments and environment of any process: a shorter
// one makes the kernel leave out their end.
func argsBuffer() []byte {
	n, err := unix.SysctlUint32("kern.argmax")
	if err != nil {
		n = 1 << 20
	}
	return make([]byte, n)
}

// procArgs are the arguments that a process was started with, and its
// environment. With a count, only the first count arguments.
func procArgs(pid int, buf []byte, count int) (argv, env []string) {
	mib := [3]int32{1, 49, int32(pid)} // CTL_KERN, KERN_PROCARGS2
	n := uintptr(len(buf))
	if _, _, e := syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), 3, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)), 0, 0); e != 0 || n < 4 {
		return nil, nil
	}
	b := buf[:n]
	argc := int(binary.LittleEndian.Uint32(b))
	b = b[4:]
	i := bytes.IndexByte(b, 0) // the program's path, then padding
	if i < 0 {
		return nil, nil
	}
	for b = b[i:]; len(b) > 0 && b[0] == 0; b = b[1:] {
	}
	for len(b) > 0 && (count == 0 || len(argv) < count) {
		i := bytes.IndexByte(b, 0)
		if i < 0 {
			i = len(b)
		}
		s := string(b[:i])
		b = b[min(i+1, len(b)):]
		switch {
		case len(argv) < argc:
			argv = append(argv, s)
		case s == "":
			return argv, env
		default:
			env = append(env, s)
		}
	}
	return argv, env
}

// kernelEnv is the environment of a process. ok is false when ps has to be
// asked.
func kernelEnv(pid int) (env []string, ok bool) {
	if !systemTool("ps", "/bin/ps") {
		return nil, false
	}
	argv, env := procArgs(pid, argsBuffer(), 0)
	return env, len(argv) > 0
}

const (
	stopped = 4 // SSTOP
	zombie  = 5 // SZOMB
)

const (
	sysProcInfo  = 336  // proc_info(2), what libproc calls
	pidInfo      = 2    // its call number of proc_pidinfo
	pidFDInfo    = 3    // and of proc_pidfdinfo
	listFDs      = 1    // PROC_PIDLISTFDS
	vnodePaths   = 9    // PROC_PIDVNODEPATHINFO
	fdVnodePath  = 2    // PROC_PIDFDVNODEPATHINFO
	fdVnode      = 1    // PROX_FDTYPE_VNODE
	vnodeInfo    = 152  // the size of a vnode_info, which a path follows
	fileInfo     = 24   // the size of a proc_fileinfo, before the vnode_info
	pathMax      = 1024 // MAXPATHLEN
	vnodePathLen = vnodeInfo + pathMax
)

func procInfo(call, pid, flavor, arg int, buf []byte) (int, error) {
	n, _, e := syscall.Syscall6(sysProcInfo, uintptr(call), uintptr(pid), uintptr(flavor), uintptr(arg), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if e != 0 {
		return 0, e
	}
	return int(n), nil
}

// kernelOpenFiles are the files that a process holds open and its working
// directory. ok is false when lsof has to be asked.
func kernelOpenFiles(pid int) (files []string, cwd string, ok bool) {
	if !systemTool("lsof", "/usr/sbin/lsof") {
		return nil, "", false
	}
	dirs := make([]byte, 2*vnodePathLen)
	if n, err := procInfo(pidInfo, pid, vnodePaths, 0, dirs); err != nil || n != len(dirs) {
		return nil, "", false
	}
	if cwd = unix.ByteSliceToString(dirs[vnodeInfo:vnodePathLen]); cwd == "" {
		return nil, "", false
	}
	fds := make([]byte, 8*256)
	for {
		n, err := procInfo(pidInfo, pid, listFDs, 0, fds)
		if err != nil {
			return nil, "", false
		}
		if n < len(fds) {
			fds = fds[:n]
			break
		}
		fds = make([]byte, 2*len(fds)) // more than fit
	}
	at := make([]byte, fileInfo+vnodePathLen)
	for ; len(fds) >= 8; fds = fds[8:] {
		if binary.LittleEndian.Uint32(fds[4:]) != fdVnode {
			continue
		}
		n, err := procInfo(pidFDInfo, pid, fdVnodePath, int(binary.LittleEndian.Uint32(fds)), at)
		if err == syscall.EBADF || err == syscall.ENOENT {
			continue // closed meanwhile, or a file with no name any more
		}
		if err != nil || n != len(at) {
			return nil, "", false
		}
		if p := unix.ByteSliceToString(at[fileInfo+vnodeInfo:]); p != "" {
			files = append(files, p)
		}
	}
	return files, cwd, true
}
