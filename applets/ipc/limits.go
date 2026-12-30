package ipc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/xo/hail/applet"
)

// limit is a line of the summary of lsipc.
type limit struct {
	name, text string
	// value is the limit. size says that it is a number of bytes.
	value uint64
	size  bool
	// used is how much is in use, when counted is true.
	used    uint64
	counted bool
}

// summaries returns the limits of the resource of the flags, or of every
// resource.
func (l *inspector) summaries() ([]info, error) {
	prefix := resources[l.resource].limits
	if l.resource != noResource && prefix == "" {
		// No limit is for POSIX shared memory and semaphores alone.
		return nil, nil
	}
	var list []limit
	for _, part := range []struct {
		prefix string
		read   func() ([]limit, error)
	}{{"MSG", l.queueLimits}, {"MQU", l.posixQueueLimits}, {"SHM", l.sharedLimits}, {"SEM", l.semaphoreLimits}} {
		if l.resource != noResource && part.prefix != prefix {
			continue
		}
		limits, err := part.read()
		if err != nil {
			return nil, err
		}
		list = append(list, limits...)
	}
	objs := make([]info, len(list))
	for i, m := range list {
		o := info{colResource: m.name, colDescription: m.text, colLimit: fmt.Sprint(m.value), colUsed: "-", colUsePercent: "-"}
		if m.size {
			o[colLimit] = l.bytesOf(m.value)
		}
		if m.counted {
			o[colUsed] = fmt.Sprint(m.used)
			o[colUsePercent] = l.percent(float64(m.used) / float64(m.value) * 100)
		}
		objs[i] = o
	}
	return objs, nil
}

// queueLimits returns the limits of the message queues.
func (l *inspector) queueLimits() ([]limit, error) {
	objs, err := l.read(applet.IPCQueue)
	if err != nil {
		return nil, err
	}
	return []limit{
		{name: "MSGMNI", text: "Number of System V message queues", value: l.kernelNumber("msgmni"), used: uint64(len(objs)), counted: true},
		{name: "MSGMAX", text: "Max size of System V message (bytes)", value: l.kernelNumber("msgmax"), size: true},
		{name: "MSGMNB", text: "Default max size of System V queue (bytes)", value: l.kernelNumber("msgmnb"), size: true},
	}, nil
}

// posixQueueLimits returns the limits of the POSIX message queues. A summary
// of every resource leaves them out on a system without such queues.
func (l *inspector) posixQueueLimits() ([]limit, error) {
	if _, ok := l.inv.Host.IPC.(applet.PosixIPC); !ok {
		if l.resource == noResource {
			return nil, nil
		}
		return nil, errNoObjects("POSIX objects")
	}
	var names []string
	fsys, rel, err := l.inv.Resolve(queueDir)
	if err == nil {
		names, err = readNames(fsys, rel)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("cannot read %s: %s", queueDir, applet.ErrorText(err))
	}
	number := func(name string) uint64 {
		if n := l.numbers("sys/fs/mqueue/" + name); len(n) > 0 {
			return n[0]
		}
		return 0
	}
	return []limit{
		{name: "MQUMNI", text: "Number of POSIX message queues", value: number("queues_max"), used: uint64(len(names)), counted: true},
		{name: "MQUMAX", text: "Max size of POSIX message (bytes)", value: number("msgsize_max"), size: true},
		{name: "MQUMNB", text: "Number of messages in POSIX message queue", value: number("msg_max")},
	}, nil
}

// sharedLimits returns the limits of shared memory.
func (l *inspector) sharedLimits() ([]limit, error) {
	objs, err := l.read(applet.IPCShared)
	if err != nil {
		return nil, err
	}
	var bytes uint64
	for _, o := range objs {
		bytes += o.unum("size")
	}
	return []limit{
		{name: "SHMMNI", text: "Shared memory segments", value: l.kernelNumber("shmmni"), used: uint64(len(objs)), counted: true},
		{name: "SHMALL", text: "Shared memory pages", value: l.kernelNumber("shmall"), used: bytes / uint64(os.Getpagesize()), counted: true},
		{name: "SHMMAX", text: "Max size of shared memory segment (bytes)", value: l.kernelNumber("shmmax"), size: true},
		{name: "SHMMIN", text: "Min size of shared memory segment (bytes)", value: 1, size: true},
	}, nil
}

// semaphoreLimits returns the limits of the semaphores of System V.
func (l *inspector) semaphoreLimits() ([]limit, error) {
	objs, err := l.read(applet.IPCSemaphores)
	if err != nil {
		return nil, err
	}
	var sems uint64
	for _, o := range objs {
		sems += o.unum("nsems")
	}
	n := append(l.readNumbers("sem"), 0, 0, 0, 0)
	return []limit{
		{name: "SEMMNI", text: "Number of semaphore identifiers", value: n[3], used: uint64(len(objs)), counted: true},
		{name: "SEMMNS", text: "Total number of semaphores", value: n[1], used: sems, counted: true},
		{name: "SEMMSL", text: "Max semaphores per semaphore set.", value: n[0]},
		{name: "SEMOPM", text: "Max number of operations per semop(2)", value: n[2]},
		{name: "SEMVMX", text: "Semaphore max value", value: semvmx},
	}, nil
}

// percent returns v as a percentage with the decimal sign of the locale. JSON
// keeps the point (D132).
func (l *inspector) percent(v float64) string {
	if l.format == jsonForm {
		return fmt.Sprintf("%.2f%%", v)
	}
	return l.signs().Fixed(v, 2) + "%"
}
