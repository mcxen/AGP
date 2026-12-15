# AcayFlower Agent Instructions

## Release Gate

- Multi-target vetting is not a release gate.
- Before creating a release, inspect the previous `release.yml` run and its GitHub Release assets. Fix failed CI before tagging.
- Local release validation is `go test ./...`, `go tool nsgo test ./...`, and packaging for iOS plus macOS.
- Windows, Linux, and Android artifacts are produced by `.github/workflows/release.yml` when the release tag is pushed.
- Bump `nsgo.yaml` `version`, commit on `main`, create a lightweight `v*` tag, and push both. Report the release as triggered until its assets are verified.

## UI Policy

- Follow the system light/dark appearance and use NSGo native controls.
- The current AcayFlower surfaces and accent colors are a custom application palette; do not describe them as a fully system-native color palette.
- Keep the four mobile tabs fixed as `播放`, `探索`, `媒体源`, `设置`.
- Keep mobile top controls mounted across HUD visibility changes and avoid real-time `BackdropFilters` over playing video.
- Do not share layout-size signals between hidden mobile tabs.
- Build navigation and settings from source capabilities instead of scattered source-key checks.
- Keep irrelevant controls hidden for the active source.

## Validation

- Use `nsgotest` for UI behavior and layout checks.
- Desktop UI acceptance covers `1320x840` and `900x760`; mobile acceptance covers the native tab shell and source-aware exploration/settings pages.
- Preserve unrelated dirty files and existing release artifacts unless the task explicitly asks to remove them.
