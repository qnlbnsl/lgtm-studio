# The pinned pasta for the Linux client

## The installation decision

On 2026-12-08, the owner decided that the Linux client installs pasta when a trusted system copy is absent.
The client stores its copy in the `pasta` folder of the adapter cache.
The installation needs neither root nor a system package manager.
A trusted system copy still takes precedence.
The client probes the selected copy before reporting a working private network.
A failed installation leaves the private network unavailable.

## The publisher and source

The publisher is Max Goltzsche, the maintainer of [podman-static](https://github.com/mgoltzsche/podman-static).
This is a third-party build of passt, rather than a release published by the passt project.
The [podman-static v6.2.1 release](https://github.com/mgoltzsche/podman-static/releases/tag/v6.2.1) contains signed archives for Linux amd64 and arm64.
Its tag resolves to commit `dd70e594f7720a0f714a63372db0c252abc2c7b7`.
The [Dockerfile at that commit](https://github.com/mgoltzsche/podman-static/blob/dd70e594f7720a0f714a63372db0c252abc2c7b7/Dockerfile) selects passt `2026_10_02.cba3570` from the upstream repository and runs `make static`.
The [release workflow](https://github.com/mgoltzsche/podman-static/blob/dd70e594f7720a0f714a63372db0c252abc2c7b7/.github/workflows/workflow.yml) invokes the signed archive build for both architectures.
The [upstream passt project](https://passt.top/passt/about/) advertises convenience static builds for x86_64, but does not advertise the required arm64 equivalent.

On 2026-12-08, both downloaded archives passed GNU Privacy Guard signature verification against the fingerprint documented in the publisher's [release verification instructions](https://github.com/mgoltzsche/podman-static/blob/dd70e594f7720a0f714a63372db0c252abc2c7b7/README.md).
The primary fingerprint is `0CCF102C4F95D89E583FF1D4F8B5AF50344BB503`.
The signing subkey fingerprint is `6E8EF2F5B1F26FF78431E3D1364FA5A62B410BA4`.
The fingerprint identifies the publisher through those instructions, rather than an independently certified identity.
The signatures cover the archives.
The Git tag itself is unsigned.

## The checksums and extracted members

The following Secure Hash Algorithm 256-bit (SHA-256) archive digests were calculated from the signature-verified downloads.
They also matched the asset digests returned by the GitHub release application programming interface (API).
The member digests were calculated from the regular `usr/local/bin/passt` file inside each verified archive.
The archive root is `podman-linux-amd64` or `podman-linux-arm64`.

| Architecture | Archive SHA-256 | Regular member SHA-256 | Member size in bytes |
| --- | --- | --- | --- |
| amd64 | `e95435d3ad37be41ec00a6b10ea5063563c9f8b485da47fbb1cbc21eb102464f` | `5df880655f33331020240ca65dc47f7e615f281f0efa722861c1198e9e524816` | 1,071,104 |
| arm64 | `8379c337701ec827bc86916478ba8953aca9992d0a08bc6b85a9de72e352f857` | `bda73f34d66362885eac002e7fe2c4bad0d27326f87837d5041421b234d7ca54` | 1,122,856 |

The download names are `podman-linux-amd64.tar.gz` and `podman-linux-arm64.tar.gz` under the pinned release.
The archive's `pasta` is a symbolic link to `passt`.
The installer extracts the regular `passt` member and stores its verified bytes as `pasta`.
Passt selects its pasta behavior from the program name.
No other Podman program or configuration is installed.
The executable and its published cache directory have mode `0500`.

The `file` command identified each extracted program as a static position-independent Executable and Linkable Format (ELF) executable for its target architecture.
The `readelf` command found neither a program interpreter nor a required shared library in either program.
The client pins both archive and member hashes in `src/client/internal/runner/adapter_pins_pasta.go`.
It verifies both hashes at installation.
It verifies the member hash again on cache resolution, during the probe, and before a launch joins its private network.
The launch guard includes that member in its verified launch manifest.
No downloaded code is vendored in the repository.
