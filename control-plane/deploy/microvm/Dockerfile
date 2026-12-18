# The Firecracker builder's image: what the worker starts, once per build, instead of a BuildKit container.
#
#   make microvm-image            (builds the two Go programs first; see the Makefile)
#
# It holds Firecracker, a guest kernel, a guest root filesystem (BuildKit, runc and the guest's init) and the
# runner that starts the VM. Nothing here is fetched at run time. Everything downloaded is pinned by checksum,
# so a changed upstream file fails the build instead of changing what runs.

ARG BUILDKIT=moby/buildkit:v0.35.2@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c

# ---- the downloads
FROM alpine:3.22 AS fetch
# Firecracker v1.19.0 for x86_64, from its GitHub release.
ARG FIRECRACKER_URL=https://github.com/firecracker-microvm/firecracker/releases/download/v1.19.0/firecracker-v1.19.0-x86_64.tgz
ARG FIRECRACKER_SHA256=400ed33374acad0ab938d0462bfcc4b86a972ea0ae36c8caaab2cf9dc9df5d4a
# The guest kernel: Firecracker's own CI kernel 6.1.141 (virtio, vsock, overlayfs, cgroup v2 and namespaces built in,
# no modules). Replace it with one built from deploy/microvm/kernel.config if you need to audit its source.
ARG KERNEL_URL=http://spec.ccfc.min.s3.amazonaws.com/firecracker-ci/v1.13/x86_64/vmlinux-6.1.141
ARG KERNEL_SHA256=b36a4a1b10f33b9cfdcde3d1a787d9c090556a3edb211cd06d1f3f9a6c7e8724
RUN apk add --no-cache curl
RUN curl -fsSL -o /fc.tgz "$FIRECRACKER_URL" && echo "$FIRECRACKER_SHA256  /fc.tgz" | sha256sum -c - \
 && mkdir /fc && tar -xzf /fc.tgz -C /fc --strip-components=1 \
 && cp /fc/firecracker-v1.19.0-x86_64 /firecracker && chmod 0755 /firecracker
RUN curl -fsSL -o /vmlinux "$KERNEL_URL" && echo "$KERNEL_SHA256  /vmlinux" | sha256sum -c -

# ---- the guest's root filesystem: BuildKit's own image, plus our init
FROM ${BUILDKIT} AS bk
FROM alpine:3.22 AS rootfs
RUN apk add --no-cache e2fsprogs
COPY --from=bk / /rootfs/
COPY build/transform-vmguest /rootfs/sbin/transform-vmguest
# The guest's root is read-only: its resolver file is written to a tmpfs at boot, and it has no other writable
# place than /dev, /run, /tmp and the scratch disk on /var/lib/buildkit.
RUN set -e; cd /rootfs; chmod 0755 sbin/transform-vmguest; rm -f etc/resolv.conf; ln -s /run/resolv.conf etc/resolv.conf; \
    mkdir -p proc sys dev run tmp var/lib/buildkit root; \
    size=$(( $(du -sm /rootfs | cut -f1) + 96 )); \
    truncate -s ${size}M /rootfs.ext4; mkfs.ext4 -q -F -m 0 -L rootfs -O ^has_journal -d /rootfs /rootfs.ext4

# ---- the runner: what runs in the build's container, as nobody, with no capabilities
FROM alpine:3.22
# e2fsprogs makes the scratch disk; iproute2 and iptables are for the network helper, which shares this container's
# network namespace and is the only thing that holds NET_ADMIN.
RUN apk add --no-cache e2fsprogs iproute2 iptables \
 && mkdir -p /opt/vm /scratch /run/vm && chown 65534:65534 /scratch /run/vm
COPY --from=fetch /firecracker /opt/vm/firecracker
COPY --from=fetch /vmlinux /opt/vm/vmlinux
COPY --from=rootfs /rootfs.ext4 /opt/vm/rootfs.ext4
COPY build/transform-vmrun /usr/local/bin/transform-vmrun
# BuildKit's client runs `buildctl dial-stdio` in the container to reach BuildKit; here that reaches the VM.
RUN ln -s transform-vmrun /usr/local/bin/buildctl
USER 65534:65534
ENTRYPOINT ["/usr/local/bin/transform-vmrun", "run"]
