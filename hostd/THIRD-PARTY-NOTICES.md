# Third-Party Notices for `wuwei-hostd`

`wuwei-hostd` is licensed under the MIT License (see `../LICENSE`).

When built with the `embedded-herdr` feature (enabled by default), `wuwei-hostd` embeds and statically links:

- **herdr-core** (`https://github.com/herdrdev/herdr-core`, tag `v0.1.23`)
  - License: **Apache License 2.0** (`https://www.apache.org/licenses/LICENSE-2.0`)
  - Upstream copyright and third-party dependency notices (including `libghostty-vt` / Ghostty) are preserved from the upstream `herdr-core` repository and accessible via `wuwei-hostd hc --licenses`.
  - No modifications were made to upstream `herdr-core` source files; `wuwei-hostd` consumes it as a Cargo dependency.
