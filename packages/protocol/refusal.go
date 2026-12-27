package protocol

// HostNameRefusal begins the answer of a daemon that does not know itself by the name in the address, with status 403. Daemons before 0.2.0 say no more than this.
const HostNameRefusal = "invalid Host header"
