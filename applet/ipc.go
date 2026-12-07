package applet

// IPCKind is a kind of object of System V IPC.
type IPCKind int

// The kinds of objects of System V IPC.
const (
	// IPCQueue is a message queue.
	IPCQueue IPCKind = iota
	// IPCSemaphores is a set of semaphores.
	IPCSemaphores
	// IPCShared is a segment of shared memory.
	IPCShared
)

// Semaphore holds what semctl gives for one semaphore of a set.
type Semaphore struct {
	// Value is the value, from GETVAL.
	Value int
	// NCount and ZCount are the numbers of processes that wait for the
	// value to grow and to be zero, from GETNCNT and GETZCNT.
	NCount, ZCount int
	// PID is the process of the last operation, from GETPID.
	PID int
}

// IPC is the part of the host that acts on the objects of System V IPC,
// which /proc/sysvipc lists, and on POSIX message queues. ipcrm removes
// them and ipcs reads the semaphores. A platform without them fails with
// an error that wraps errors.ErrUnsupported.
type IPC interface {
	// Remove removes the object id of the kind kind, as IPC_RMID does.
	Remove(kind IPCKind, id int) error
	// Semaphore returns the semaphore num of the set id.
	Semaphore(id, num int) (Semaphore, error)
	// UnlinkQueue removes the POSIX message queue name, as mq_unlink
	// does. name starts with "/".
	UnlinkQueue(name string) error
}

// QueueBytesReader is a part IPC that also reads the most bytes that a
// message queue can hold, its msg_qbytes. ipcs -i asks for it. A host
// whose part IPC lacks it shows 0, as ipcs does when IPC_STAT fails.
type QueueBytesReader interface {
	// QueueBytes returns msg_qbytes of the queue id, from IPC_STAT.
	QueueBytes(id int) (uint64, error)
}
