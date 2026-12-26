package nmap

// common holds the ports of services that people run, with the most likely
// one first. It gives the order of -F and --top-ports. A scan without -p
// takes the ports of it above 1023, and each port below 1024 that has a name.
//
// hail wrote this list from general knowledge of common software: the ports
// that the documents of these programs give as their default. It is not a
// measurement. It does not come from the output, the data or the documents of
// Nmap, whose list comes from its own measurements and has another license
// (D93). The order follows these questions:
//
//   - Does almost each network have the service? The web, SSH, DNS, the files
//     and the desktop of Windows, mail and printers come first.
//   - Does a server or a developer often run it? Databases, queues, the second
//     ports of the web and the tools of containers come next.
//   - Does it belong to one kind of device or product? Those ports come last.
//
// To add a port, put it in the group of its kind. The first 100 are the ports
// of -F, so keep the ones that most people need there.
var common = [...]uint16{
	// the web, SSH, names, and the files and the desktop of Windows
	443, 80, 22, 445, 3389, 53, 139, 135, 8080, 8443,
	// mail
	25, 587, 993, 143, 465, 995, 110,
	// files, printers, old terminals and remote screens
	21, 23, 631, 9100, 515, 2049, 111, 873, 548, 5900,
	// databases and caches
	3306, 5432, 6379, 27017, 1433, 1521, 9200, 11211,
	// users and their rights
	389, 636, 88, 464, 3268, 3269,
	// the web on other ports: programs of developers, consoles, proxies
	8000, 8888, 3000, 5000, 9000, 9090, 8081, 8008, 8088, 8082,
	5173, 4200, 8001, 3128, 9443, 10000,
	// containers and clusters
	6443, 2375, 2376, 10250, 2379,
	// queues, metrics and logs
	9092, 5672, 15672, 1883, 8883, 5601, 3100, 9093, 9091, 2181,
	// other services of many networks
	5985, 5986, 1723, 5060, 5061, 554, 1080, 179, 5901, 5357,
	8009, 7000, 32400, 8123, 62078, 2222, 1900, 8006, 5001, 49152,
	3001, 8083, 8086, 8181, 8200, 8500, 9001, 6000,
	// The first 100 end here.

	// the web on more ports
	81, 8010, 8084, 8085, 8087, 8089, 8090,
	8444, 8880, 8889, 9080, 9999, 3333, 4000,
	4321, 5555, 7001, 7002, 7070, 7080, 8002, 8100, 8118, 8180,
	8280, 8800, 9002, 9988, 1313, 4433, 4443, 2082, 2083, 2086,
	2087, 2095, 2096, 6006, 8501, 8787,
	// more databases, search and storage
	3307, 33060, 5433, 6432, 6380, 26379, 16379, 27018, 27019, 9300,
	7474, 7687, 9042, 9160, 5984, 6984, 8091, 8092, 26257, 28015,
	8529, 1434, 1522, 50000, 3050, 5439, 8983, 9009, 7199,
	19530, 6333, 6334, 7700, 8108, 1527, 9004, 3260, 6789, 24007,
	// more of containers, clusters and automation
	2377, 2380, 4243, 5002, 7946, 10255, 10256, 10257, 10259, 30000,
	8300, 8301, 8600, 4646, 4647, 8201, 9153, 15000, 15021,
	50051, 8140, 4505, 4506, 5050, 9418, 3690,
	// more queues, metrics and logs
	5671, 61613, 61616, 8161, 4222, 6222, 8222, 9094, 6650, 4369,
	25672, 4150, 4151, 4160, 4161, 5044, 9600, 24224, 12201, 1514,
	2003, 2004, 4317, 4318, 16686, 14268, 9411, 10050, 10051, 5666,
	19999, 3200, 8125, 8428, 9115, 9187, 9104, 9121,
	// more of remote screens, terminals and tunnels
	5800, 5902, 5903, 6001, 2022, 8022, 1194, 1701, 5938,
	9050, 9051, 3478, 5349, 4822, 4899,
	// jobs of large data
	7077, 4040, 8020, 8042, 9870, 50070, 50075, 18080, 8188, 16010,
	2888, 3888, 10002,
	// servers of programs in Java, and their consoles
	4848, 9990, 1099, 8005, 7004, 9043, 9060, 4444, 9010, 5005,
	8453, 50050,
	// chat, voice and games
	6667, 6697, 5222, 5223, 5269, 5280, 8448, 64738, 25565, 27015,
	2302, 30033, 10011, 6112, 7777, 1720, 2000,
	// media, homes and small devices
	1935, 8554, 3689, 1400, 8096, 8920, 7878, 8989, 6767, 9117,
	51413, 6881, 8112, 49153, 49154, 5353, 2869, 37777, 34567, 8899,
	6466, 6467, 8060, 5540, 6053, 1880, 8291, 8728, 8729, 7547,
	// machines, buildings and factories
	902, 903, 5480, 623, 16992, 16993, 5120, 17988, 17990, 1311,
	4786, 102, 502, 20000, 44818, 47808, 1911, 4840, 2404,
	// ports that Windows gives its own services
	47001, 49155, 49156, 49157, 49664, 49665, 49666, 49667, 49668,
	2179, 1801, 2103, 2105, 2107, 5040, 6516, 9389,
	// other old and common services below 1024
	113, 119, 563, 79, 513, 514, 512, 37, 13, 7,
	9, 19, 264, 427, 543, 544, 593, 990, 989, 992,
	106, 49, 70, 194, 220, 444, 500, 666, 749, 808,
	843, 860, 888, 991, 994, 1000,
}
