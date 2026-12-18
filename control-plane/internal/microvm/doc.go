// Package microvm holds the parts shared by the Firecracker builder's three programs: the worker
// (internal/build), the runner inside the build's container (cmd/transform-vmrun) and the guest's init
// (cmd/transform-vmguest). Everything here is plain data and small functions, so that it can be tested
// without a VM: the Firecracker configuration, the kernel command line that carries the guest's network
// settings, the guest's network commands, and the vsock handshake.
package microvm
