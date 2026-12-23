//gomodjail:confined
module github.com/containerd/nerdctl/v2

go 1.26.11

// containerd, Docker/Moby, OCI, and golang.org/x packages are trusted
//gosocialcheck:trusted
require (
	github.com/containerd/accelerated-container-image v1.4.5 //gomodjail:unconfined
	github.com/containerd/callscreen v0.1.0 //gomodjail:unconfined
	github.com/containerd/cgroups/v3 v3.1.3 //gomodjail:unconfined
	github.com/containerd/console v1.0.5 //gomodjail:unconfined
	github.com/containerd/containerd/api v1.12.0 //gomodjail:unconfined
	github.com/containerd/containerd/v2 v2.4.4 //gomodjail:unconfined
	github.com/containerd/continuity v0.5.0 //gomodjail:unconfined
	github.com/containerd/errdefs v1.0.0
	github.com/containerd/fifo v1.1.0 //gomodjail:unconfined
	github.com/containerd/go-cni v1.1.15 //gomodjail:unconfined
	github.com/containerd/imgcrypt/v2 v2.0.3 //gomodjail:unconfined
	github.com/containerd/log v0.2.0 //gomodjail:unconfined
	github.com/containerd/nerdctl/mod/tigron v0.0.0 //gomodjail:unconfined
	github.com/containerd/nydus-snapshotter v0.16.1 //gomodjail:unconfined
	github.com/containerd/platforms v1.0.0-rc.5 //gomodjail:unconfined
	github.com/containerd/stargz-snapshotter v0.19.1 //gomodjail:unconfined
	github.com/containerd/stargz-snapshotter/estargz v0.19.1 //gomodjail:unconfined
	github.com/containerd/stargz-snapshotter/ipfs v0.19.1 //gomodjail:unconfined
	github.com/containerd/typeurl/v2 v2.3.0
	github.com/docker/cli v29.10.2+incompatible //gomodjail:unconfined
	github.com/docker/go-connections v0.8.2 //gomodjail:unconfined
	github.com/docker/go-units v0.5.0
	github.com/moby/buildkit v0.35.2
	github.com/moby/moby/client v0.6.4 //gomodjail:unconfined
	github.com/moby/moby/v2 v2.0.0-beta.31 //gomodjail:unconfined
	github.com/moby/sys/mount v0.3.5 //gomodjail:unconfined
	github.com/moby/sys/mountinfo v0.8.0 //gomodjail:unconfined
	github.com/moby/sys/signal v0.7.1 //gomodjail:unconfined
	github.com/moby/sys/user v0.5.1 //gomodjail:unconfined
	github.com/moby/sys/userns v0.2.1 //gomodjail:unconfined
	github.com/moby/term v0.5.2 //gomodjail:unconfined
	github.com/opencontainers/go-digest v1.0.0
	github.com/opencontainers/image-spec v1.1.1
	github.com/opencontainers/runtime-spec v1.3.0
	github.com/opencontainers/selinux v1.15.1 //gomodjail:unconfined
	golang.org/x/crypto v0.62.0
	golang.org/x/net v0.65.0 //gomodjail:unconfined
	golang.org/x/sync v0.25.0 //gomodjail:unconfined
	golang.org/x/sys v0.51.0 //gomodjail:unconfined
	golang.org/x/term v0.49.0 //gomodjail:unconfined
	golang.org/x/text v0.45.0
)

require (
	github.com/Masterminds/semver/v3 v3.5.0
	github.com/Microsoft/go-winio v0.6.4
	github.com/Microsoft/hcsshim v0.15.0
	github.com/compose-spec/compose-go/v2 v2.18.0 //gomodjail:unconfined
	github.com/containernetworking/cni v1.3.1 //gomodjail:unconfined
	github.com/containernetworking/plugins v1.10.0 //gomodjail:unconfined
	github.com/coreos/go-iptables v0.8.0 //gomodjail:unconfined
	github.com/coreos/go-systemd/v22 v22.8.0 //gomodjail:unconfined
	github.com/cyphar/filepath-securejoin v0.7.0 //gomodjail:unconfined
	github.com/distribution/reference v0.6.0
	github.com/fahedouch/go-logrotate v0.3.0 //gomodjail:unconfined
	github.com/fatih/color v1.19.0 //gomodjail:unconfined
	github.com/fluent/fluent-logger-golang v1.10.2 //gomodjail:unconfined
	github.com/fsnotify/fsnotify v1.10.1 //gomodjail:unconfined
	github.com/go-viper/mapstructure/v2 v2.5.0
	github.com/ipfs/go-cid v0.6.2 //gomodjail:unconfined
	github.com/klauspost/compress v1.21.0
	github.com/mattn/go-isatty v0.0.24 //gomodjail:unconfined
	github.com/muesli/cancelreader v0.2.2 //gomodjail:unconfined
	github.com/pelletier/go-toml/v2 v2.4.3
	github.com/rootless-containers/bypass4netns v0.4.2 //gomodjail:unconfined
	github.com/rootless-containers/rootlesskit/v3 v3.4.0 //gomodjail:unconfined
	github.com/spf13/cobra v1.10.2 //gomodjail:unconfined
	github.com/spf13/pflag v1.1.0 //gomodjail:unconfined
	github.com/vishvananda/netlink v1.3.1 //gomodjail:unconfined
	github.com/vishvananda/netns v0.0.5 //gomodjail:unconfined
	github.com/yuchanns/srslog v1.1.0 //gomodjail:unconfined
	go.yaml.in/yaml/v3 v3.0.6
	go4.org/netipx v0.0.0-20231129151722-fdeea329fbba
	gotest.tools/v3 v3.5.2 //gomodjail:unconfined
	tags.cncf.io/container-device-interface v1.1.2 //gomodjail:unconfined
)

//gosocialcheck:trusted
require (
	github.com/containerd/errdefs/pkg v0.3.0 // indirect
	//gomodjail:unconfined
	github.com/containerd/go-runc v1.2.1 // indirect
	github.com/containerd/log/otel v0.1.0 // indirect
	github.com/containerd/plugin v1.1.0 // indirect
	//gomodjail:unconfined
	github.com/containerd/ttrpc v1.2.10 // indirect
	//gomodjail:unconfined
	github.com/docker/docker-credential-helpers v0.9.9 // indirect
	github.com/moby/docker-image-spec v1.3.1 // indirect
	github.com/moby/locker v1.0.1 // indirect
	github.com/moby/moby/api v1.57.1 // indirect
	github.com/moby/sys/symlink v0.3.0 // indirect
	golang.org/x/exp v0.0.0-20260908205506-85c1c2202aba // indirect
)

require (
	cyphar.com/go-pathrs v0.2.5 // indirect
	github.com/Azure/go-ansiterm v0.0.0-20261013165250-51075c6ea6bc // indirect
	github.com/ProtonMail/go-crypto v1.4.1 // indirect
	github.com/agext/levenshtein v1.2.3 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	//gomodjail:unconfined
	github.com/cilium/ebpf v0.22.0 // indirect
	github.com/cloudflare/circl v1.6.3 // indirect
	//gomodjail:unconfined
	github.com/containers/ocicrypt v1.3.2 // indirect
	//gomodjail:unconfined
	github.com/creack/pty v1.1.24 // indirect
	//gomodjail:unconfined
	github.com/djherbis/times v1.6.0 // indirect
	github.com/felixge/httpsnoop v1.1.0 // indirect
	github.com/go-jose/go-jose/v4 v4.1.7 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	//gomodjail:unconfined
	github.com/godbus/dbus/v5 v5.2.4 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	//gomodjail:unconfined
	github.com/google/uuid v1.6.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	//gomodjail:unconfined
	github.com/klauspost/cpuid/v2 v2.2.8 // indirect
	github.com/mattn/go-colorable v0.1.14 // indirect
	//gomodjail:unconfined
	github.com/mattn/go-shellwords v1.0.16 // indirect
	//gomodjail:unconfined
	github.com/miekg/pkcs11 v1.1.2 // indirect
	github.com/minio/sha256-simd v1.0.1 // indirect
	//gomodjail:unconfined
	github.com/mitchellh/go-homedir v1.1.0 // indirect
	github.com/mr-tron/base58 v1.3.0 // indirect
	github.com/multiformats/go-base32 v0.1.0 // indirect
	github.com/multiformats/go-base36 v0.2.0 // indirect
	//gomodjail:unconfined
	github.com/multiformats/go-multiaddr v0.16.1 // indirect
	github.com/multiformats/go-multibase v0.3.0 // indirect
	//gomodjail:unconfined
	github.com/multiformats/go-multihash v0.2.3 // indirect
	github.com/multiformats/go-varint v0.1.0 // indirect
	github.com/petermattis/goid v0.0.0-20240813172612-4fcff4a6cae7 // indirect
	github.com/philhofer/fwd v1.2.0 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/planetscale/vtprotobuf v0.6.1-0.20240319094008-0393e58bdf10 // indirect
	//gomodjail:unconfined
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.1 // indirect
	github.com/sasha-s/go-deadlock v0.3.5 // indirect
	//gomodjail:unconfined
	github.com/sirupsen/logrus v1.10.2 // indirect
	github.com/smallstep/pkcs7 v0.2.1 // indirect
	github.com/spaolacci/murmur3 v1.1.0 // indirect
	//gomodjail:unconfined
	github.com/stefanberger/go-pkcs11uri v0.0.0-20230803200340-78284954bff6 // indirect
	//gomodjail:unconfined
	github.com/tinylib/msgp v1.4.0 // indirect
	github.com/tonistiigi/go-csvvalue v0.0.0-20240814133006-030d3b2625d0 // indirect
	//gomodjail:unconfined
	github.com/vbatts/tar-split v0.12.3 // indirect
	github.com/xhit/go-str2duration/v2 v2.1.0 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	//gomodjail:unconfined
	go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.72.0 // indirect
	//gomodjail:unconfined
	go.opentelemetry.io/otel v1.47.0 // indirect
	go.opentelemetry.io/otel/log v1.47.0 // indirect
	go.opentelemetry.io/otel/metric v1.47.0 // indirect
	go.opentelemetry.io/otel/sdk v1.47.0 // indirect
	go.opentelemetry.io/otel/trace v1.47.0 // indirect
	//gomodjail:unconfined
	go.yaml.in/yaml/v4 v4.0.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261012220534-4341edf3f941 // indirect
	//gomodjail:unconfined
	google.golang.org/grpc v1.85.1 // indirect
	//gomodjail:unconfined
	google.golang.org/protobuf v1.36.12 // indirect
	//gomodjail:unconfined
	lukechampine.com/blake3 v1.3.0 // indirect
	tags.cncf.io/container-device-interface/specs-go v1.1.1 // indirect
)

replace github.com/containerd/nerdctl/mod/tigron v0.0.0 => ./mod/tigron
