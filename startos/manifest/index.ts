import { setupManifest } from '@start9labs/start-sdk'
import { long, short } from './i18n'

export const manifest = setupManifest({
  id: 'kiln',
  title: 'Kiln',
  license: 'MIT',
  packageRepo: 'https://github.com/paulscode/kiln',
  upstreamRepo: 'https://github.com/paulscode/kiln',
  marketingUrl: 'https://github.com/paulscode/kiln',
  donationUrl: null,
  description: { short, long },
  // Stated rather than left to the SDK's default, so the registry never offers
  // a release to a server older than the one it was tested on.
  osVersion: '0.4.2',
  // `main`: settings, certificates, clients and build history; backed up.
  // `cache`: BuildKit's state; large, rebuildable, and never backed up.
  volumes: ['main', 'cache'],
  images: {
    main: {
      source: { dockerBuild: { workdir: '.', dockerfile: 'Dockerfile' } },
      arch: ['x86_64', 'aarch64', 'riscv64'],
      // A build node exists to avoid emulation. On an architecture with no
      // image, do not offer one that would run emulated.
      emulateMissing: false,
    },
  },
  // Building anything worthwhile next to StartOS itself needs a 4 GB-class
  // machine. This is compared with the host's total RAM in bytes; boards sold
  // as 2 GB report a little under 2 GiB and are left out on purpose.
  hardwareRequirements: {
    ram: 2 * 1024 ** 3,
  },
  // /dev/fuse, for the fuse-overlayfs snapshotter BuildKit falls back to where
  // the kernel refuses overlayfs to this container. It is not used when
  // overlayfs works, which it does on every system Kiln has run on; it is here
  // so an untested system (riscv64, a different data filesystem) degrades to a
  // slower snapshotter instead of to none.
  userspaceFilesystems: true,
  // `virtualNetworking` is deliberately not set. It grants /dev/net/tun, which
  // Kiln does not use: BuildKit's bridge network needs only the network
  // capabilities every StartOS service already has inside its own container.
  // Tested with the flag off on StartOS 0.4.2.1 (aarch64) and 0.4.3 (x86_64).
})
