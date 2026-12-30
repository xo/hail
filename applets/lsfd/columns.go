package lsfd

import (
	"strings"

	"github.com/xo/hail/applets/internal/smartcols"
)

// The columns of lsfd.
const (
	colAnon = iota
	colAssoc
	colBlockDriver
	colBPFMapID
	colBPFMapType
	colBPFMapTypeRaw
	colBPFName
	colBPFProgID
	colBPFProgTag
	colBPFProgType
	colBPFProgTypeRaw
	colCharDriver
	colCommand
	colDeleted
	colDev
	colDevType
	colEndpoints
	colEventfdID
	colEventpollTargets
	colFD
	colFlags
	colFUID
	colInetLocal
	colInetRemote
	colInet6Local
	colInet6Remote
	colInode
	colInotifyInodes
	colInotifyInodesRaw
	colKName
	colKThread
	colMajMin
	colMapLen
	colMiscDev
	colMountID
	colMode
	colName
	colNetlinkGroups
	colNetlinkLocalPort
	colNetlinkProtocol
	colNlink
	colNSName
	colNSType
	colOwner
	colPacketIface
	colPacketProtocol
	colPacketProtocolRaw
	colPartition
	colPID
	colPIDFDComm
	colPIDFDNSPID
	colPIDFDPID
	colPingID
	colPos
	colPtmxTTYIndex
	colRawProtocol
	colRawProtocolRaw
	colRdev
	colSignalfdMask
	colSize
	colSockListening
	colSockNetNS
	colSockProto
	colSockShutdown
	colSockState
	colSockType
	colSource
	colStatType
	colTCPLocal
	colTCPRemote
	colTCPLocalPort
	colTCPRemotePort
	colTID
	colTimerfdClock
	colTimerfdInterval
	colTimerfdRemaining
	colTunDevNetNS
	colTunIface
	colType
	colUDPLocal
	colUDPRemote
	colUDPLocalPort
	colUDPRemotePort
	colUDPLiteLocal
	colUDPLiteRemote
	colUDPLiteLocalPort
	colUDPLiteRemotePort
	colUID
	colUnixPeer
	colUnixPath
	colUser
	colVsockLocal
	colVsockRemote
	colVsockLocalID
	colVsockRemoteID
	colVsockLocalPort
	colVsockRemotePort
	colXmode
)

// columns describes the columns, in the order of --list-columns.
var columns = [...]struct {
	smartcols.Column
	help string
}{
	colAnon:              {smartcols.Column{Name: "AINODECLASS", Right: true}, "the class of an anonymous inode, such as eventfd"},
	colAssoc:             {smartcols.Column{Name: "ASSOC", Right: true}, "how the process has the file: a descriptor, or a name such as cwd or mem"},
	colBlockDriver:       {smartcols.Column{Name: "BLKDRV", Right: true}, "the driver of a block device, from /proc/devices"},
	colBPFMapID:          {smartcols.Column{Name: "BPF-MAP.ID", Kind: smartcols.Number, Right: true}, "the number of the BPF map"},
	colBPFMapType:        {smartcols.Column{Name: "BPF-MAP.TYPE", Right: true}, "the type of the BPF map"},
	colBPFMapTypeRaw:     {smartcols.Column{Name: "BPF-MAP.TYPE.RAW", Kind: smartcols.Number, Right: true}, "the number of the type of the BPF map"},
	colBPFName:           {smartcols.Column{Name: "BPF.NAME"}, "the name of a BPF object, which hail does not read"},
	colBPFProgID:         {smartcols.Column{Name: "BPF-PROG.ID", Kind: smartcols.Number, Right: true}, "the number of the BPF program"},
	colBPFProgTag:        {smartcols.Column{Name: "BPF-PROG.TAG", Right: true}, "the tag of the BPF program"},
	colBPFProgType:       {smartcols.Column{Name: "BPF-PROG.TYPE", Right: true}, "the type of the BPF program"},
	colBPFProgTypeRaw:    {smartcols.Column{Name: "BPF-PROG.TYPE.RAW", Kind: smartcols.Number, Right: true}, "the number of the type of the BPF program"},
	colCharDriver:        {smartcols.Column{Name: "CHRDRV", Right: true}, "the driver of a character device, from /proc/devices"},
	colCommand:           {smartcols.Column{Name: "COMMAND", Cut: true}, "the name of the command"},
	colDeleted:           {smartcols.Column{Name: "DELETED", Kind: smartcols.Bool, Right: true}, "whether no folder has the file any more"},
	colDev:               {smartcols.Column{Name: "DEV", Right: true}, "the device that holds the file, as MAJOR:MINOR"},
	colDevType:           {smartcols.Column{Name: "DEVTYPE", Right: true}, "blk or char for a device, and nodev for another file"},
	colEndpoints:         {smartcols.Column{Name: "ENDPOINTS", Kind: smartcols.Array, Split: true}, "the other ends of a pipe, a socket or a terminal, as PID,COMMAND,ASSOC and the access"},
	colEventfdID:         {smartcols.Column{Name: "EVENTFD.ID", Kind: smartcols.Number, Right: true}, "the number of the eventfd"},
	colEventpollTargets:  {smartcols.Column{Name: "EVENTPOLL.TFDS", Kind: smartcols.Numbers, Split: true}, "the descriptors that the eventpoll file waits for"},
	colFD:                {smartcols.Column{Name: "FD", Kind: smartcols.Number, Right: true}, "the number of the descriptor"},
	colFlags:             {smartcols.Column{Name: "FLAGS", Right: true}, "the flags of the open file"},
	colFUID:              {smartcols.Column{Name: "FUID", Kind: smartcols.Number, Right: true}, "the number of the user that owns the file"},
	colInetLocal:         {smartcols.Column{Name: "INET.LADDR", Right: true}, "the local address of IPv4"},
	colInetRemote:        {smartcols.Column{Name: "INET.RADDR", Right: true}, "the remote address of IPv4"},
	colInet6Local:        {smartcols.Column{Name: "INET6.LADDR", Right: true}, "the local address of IPv6"},
	colInet6Remote:       {smartcols.Column{Name: "INET6.RADDR", Right: true}, "the remote address of IPv6"},
	colInode:             {smartcols.Column{Name: "INODE", Kind: smartcols.Number, Right: true}, "the number of the inode"},
	colInotifyInodes:     {smartcols.Column{Name: "INOTIFY.INODES", Kind: smartcols.Array, Split: true}, "the inodes that the inotify file watches, with the source of each"},
	colInotifyInodesRaw:  {smartcols.Column{Name: "INOTIFY.INODES.RAW", Kind: smartcols.Array, Split: true}, "the inodes that the inotify file watches, with the device of each"},
	colKName:             {smartcols.Column{Name: "KNAME", Cut: true}, "the name of the file, as the kernel gives it"},
	colKThread:           {smartcols.Column{Name: "KTHREAD", Kind: smartcols.Bool, Right: true}, "whether the process is a thread of the kernel"},
	colMajMin:            {smartcols.Column{Name: "MAJ:MIN", Right: true}, "the device of a device file, or the device that holds another file"},
	colMapLen:            {smartcols.Column{Name: "MAPLEN", Kind: smartcols.Number, Right: true}, "the length of the map in pages"},
	colMiscDev:           {smartcols.Column{Name: "MISCDEV", Right: true}, "the name of a misc device, from /proc/misc"},
	colMountID:           {smartcols.Column{Name: "MNTID", Kind: smartcols.Number, Right: true}, "the number of the mount"},
	colMode:              {smartcols.Column{Name: "MODE", Right: true}, "the access: read, write and execute"},
	colName:              {smartcols.Column{Name: "NAME", Cut: true}, "the name of the file, or what is known about a file without a name"},
	colNetlinkGroups:     {smartcols.Column{Name: "NETLINK.GROUPS", Kind: smartcols.Number, Right: true}, "the groups of the netlink socket"},
	colNetlinkLocalPort:  {smartcols.Column{Name: "NETLINK.LPORT", Kind: smartcols.Number, Right: true}, "the local port of the netlink socket"},
	colNetlinkProtocol:   {smartcols.Column{Name: "NETLINK.PROTOCOL", Right: true}, "the protocol of the netlink socket"},
	colNlink:             {smartcols.Column{Name: "NLINK", Kind: smartcols.Number, Right: true}, "the count of links"},
	colNSName:            {smartcols.Column{Name: "NS.NAME", Right: true}, "the name of the namespace, as TYPE:[INODE]"},
	colNSType:            {smartcols.Column{Name: "NS.TYPE", Right: true}, "the type of the namespace"},
	colOwner:             {smartcols.Column{Name: "OWNER", Right: true}, "the name of the user that owns the file"},
	colPacketIface:       {smartcols.Column{Name: "PACKET.IFACE", Right: true}, "the interface of the packet socket"},
	colPacketProtocol:    {smartcols.Column{Name: "PACKET.PROTOCOL", Right: true}, "the protocol of the packet socket"},
	colPacketProtocolRaw: {smartcols.Column{Name: "PACKET.PROTOCOL.RAW", Kind: smartcols.Number, Right: true}, "the number of the protocol of the packet socket"},
	colPartition:         {smartcols.Column{Name: "PARTITION", Right: true}, "the name of the block device, from /proc/partitions"},
	colPID:               {smartcols.Column{Name: "PID", Kind: smartcols.Number, Right: true, Hint: 5}, "the number of the process"},
	colPIDFDComm:         {smartcols.Column{Name: "PIDFD.COMM", Cut: true}, "the command of the process that the pidfd names"},
	colPIDFDNSPID:        {smartcols.Column{Name: "PIDFD.NSPID"}, "the numbers of that process in its PID namespaces"},
	colPIDFDPID:          {smartcols.Column{Name: "PIDFD.PID", Kind: smartcols.Number, Right: true, Hint: 5}, "the number of that process"},
	colPingID:            {smartcols.Column{Name: "PING.ID", Kind: smartcols.Number, Right: true}, "the number of the echo requests of the socket"},
	colPos:               {smartcols.Column{Name: "POS", Kind: smartcols.Number, Right: true, Hint: 5}, "the position in the file"},
	colPtmxTTYIndex:      {smartcols.Column{Name: "PTMX.TTY-INDEX", Kind: smartcols.Number, Right: true}, "the number of the terminal of the other side"},
	colRawProtocol:       {smartcols.Column{Name: "RAW.PROTOCOL", Right: true}, "the protocol of the raw socket"},
	colRawProtocolRaw:    {smartcols.Column{Name: "RAW.PROTOCOL.RAW", Kind: smartcols.Number, Right: true}, "the number of the protocol of the raw socket"},
	colRdev:              {smartcols.Column{Name: "RDEV", Right: true}, "the number of the device that a device file names"},
	colSignalfdMask:      {smartcols.Column{Name: "SIGNALFD.MASK", Right: true}, "the signals that the signalfd takes"},
	colSize:              {smartcols.Column{Name: "SIZE", Kind: smartcols.Number, Right: true, Hint: 4}, "the size of the file"},
	colSockListening:     {smartcols.Column{Name: "SOCK.LISTENING", Kind: smartcols.Bool, Right: true}, "whether the socket listens"},
	colSockNetNS:         {smartcols.Column{Name: "SOCK.NETNS", Kind: smartcols.Number, Right: true}, "the inode of the network namespace of the socket"},
	colSockProto:         {smartcols.Column{Name: "SOCK.PROTONAME", Right: true}, "the name of the protocol of the socket"},
	colSockShutdown:      {smartcols.Column{Name: "SOCK.SHUTDOWN", Right: true}, "the directions that are still open, as r and w"},
	colSockState:         {smartcols.Column{Name: "SOCK.STATE", Right: true}, "the state of the socket"},
	colSockType:          {smartcols.Column{Name: "SOCK.TYPE", Right: true}, "the type of the socket"},
	colSource:            {smartcols.Column{Name: "SOURCE", Right: true}, "the file system, the partition or the driver of the file"},
	colStatType:          {smartcols.Column{Name: "STTYPE", Right: true}, "the type of the file, as stat gives it"},
	colTCPLocal:          {smartcols.Column{Name: "TCP.LADDR", Right: true}, "the local address and port of TCP"},
	colTCPRemote:         {smartcols.Column{Name: "TCP.RADDR", Right: true}, "the remote address and port of TCP"},
	colTCPLocalPort:      {smartcols.Column{Name: "TCP.LPORT", Kind: smartcols.Number, Right: true}, "the local port of TCP"},
	colTCPRemotePort:     {smartcols.Column{Name: "TCP.RPORT", Kind: smartcols.Number, Right: true}, "the remote port of TCP"},
	colTID:               {smartcols.Column{Name: "TID", Kind: smartcols.Number, Right: true, Hint: 5}, "the number of the thread"},
	colTimerfdClock:      {smartcols.Column{Name: "TIMERFD.CLOCKID", Right: true}, "the clock of the timer"},
	colTimerfdInterval:   {smartcols.Column{Name: "TIMERFD.INTERVAL", Kind: smartcols.Float, Right: true}, "the time between two ends of the timer, in seconds"},
	colTimerfdRemaining:  {smartcols.Column{Name: "TIMERFD.REMAINING", Kind: smartcols.Float, Right: true}, "the time to the end of the timer, in seconds"},
	colTunDevNetNS:       {smartcols.Column{Name: "TUN.DEVNETNS", Kind: smartcols.Number, Right: true}, "the inode of the network namespace of the TUN or TAP interface"},
	colTunIface:          {smartcols.Column{Name: "TUN.IFACE", Right: true}, "the interface of the TUN or TAP device"},
	colType:              {smartcols.Column{Name: "TYPE", Right: true}, "the type of the file, with the class of a socket or of an anonymous inode"},
	colUDPLocal:          {smartcols.Column{Name: "UDP.LADDR", Right: true}, "the local address and port of UDP"},
	colUDPRemote:         {smartcols.Column{Name: "UDP.RADDR", Right: true}, "the remote address and port of UDP"},
	colUDPLocalPort:      {smartcols.Column{Name: "UDP.LPORT", Kind: smartcols.Number, Right: true}, "the local port of UDP"},
	colUDPRemotePort:     {smartcols.Column{Name: "UDP.RPORT", Kind: smartcols.Number, Right: true}, "the remote port of UDP"},
	colUDPLiteLocal:      {smartcols.Column{Name: "UDPLITE.LADDR", Right: true}, "the local address and port of UDP-Lite"},
	colUDPLiteRemote:     {smartcols.Column{Name: "UDPLITE.RADDR", Right: true}, "the remote address and port of UDP-Lite"},
	colUDPLiteLocalPort:  {smartcols.Column{Name: "UDPLITE.LPORT", Kind: smartcols.Number, Right: true}, "the local port of UDP-Lite"},
	colUDPLiteRemotePort: {smartcols.Column{Name: "UDPLITE.RPORT", Kind: smartcols.Number, Right: true}, "the remote port of UDP-Lite"},
	colUID:               {smartcols.Column{Name: "UID", Kind: smartcols.Number, Right: true}, "the number of the user of the process"},
	colUnixPeer:          {smartcols.Column{Name: "UNIX.IPEER", Kind: smartcols.Number, Right: true}, "the inode of the other end of the UNIX socket"},
	colUnixPath:          {smartcols.Column{Name: "UNIX.PATH"}, "the name of the UNIX socket"},
	colUser:              {smartcols.Column{Name: "USER", Right: true}, "the name of the user of the process"},
	colVsockLocal:        {smartcols.Column{Name: "VSOCK.LADDR", Right: true}, "the local address of the vsock socket, as CID:PORT"},
	colVsockRemote:       {smartcols.Column{Name: "VSOCK.RADDR", Right: true}, "the remote address of the vsock socket, as CID:PORT"},
	colVsockLocalID:      {smartcols.Column{Name: "VSOCK.LCID", Kind: smartcols.Number, Right: true}, "the local context of the vsock socket"},
	colVsockRemoteID:     {smartcols.Column{Name: "VSOCK.RCID", Kind: smartcols.Number, Right: true}, "the remote context of the vsock socket"},
	colVsockLocalPort:    {smartcols.Column{Name: "VSOCK.LPORT", Kind: smartcols.Number, Right: true}, "the local port of the vsock socket"},
	colVsockRemotePort:   {smartcols.Column{Name: "VSOCK.RPORT", Kind: smartcols.Number, Right: true}, "the remote port of the vsock socket"},
	colXmode:             {smartcols.Column{Name: "XMODE", Right: true}, "the access as MODE, with D for a deleted file, L or l for a lock and m for a file that a process waits for"},
}

// columnID returns the number of the column name, in any case, or -1.
func columnID(name string) int {
	for i := range columns {
		if strings.EqualFold(columns[i].Name, name) {
			return i
		}
	}
	return -1
}

// findColumn returns the number of the column name and the type of its values
// for a filter.
func findColumn(name string) (int, smartcols.Kind, bool) {
	id := columnID(name)
	if id < 0 {
		return 0, smartcols.String, false
	}
	return id, columns[id].Kind, true
}

// The columns that lsfd shows without --output.
var (
	processColumns = []int{colCommand, colPID, colUser, colAssoc, colXmode, colType, colSource, colMountID, colInode, colName}
	threadColumns  = []int{colCommand, colPID, colTID, colUser, colAssoc, colXmode, colType, colSource, colMountID, colInode, colName}
)
