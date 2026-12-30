# dist

This directory holds generated Android APK artifacts. The APK files are build outputs and are
not committed to Git (see `.gitignore`); the source and build instructions live in
[`apk-src/`](../apk-src/README.md).

Produce an artifact from the repository root:

```bash
./scripts/build-apk.sh --variant debug
./scripts/build-apk.sh --variant release --version 0.1.0 --version-code 1
```

Expected files:

- `sw-helper-<version>-debug.apk`
- `sw-helper-<version>-release.apk`
- matching `.sha256` files

Verify on macOS/Linux:

```bash
cd dist
shasum -a 256 -c sw-helper-<version>-debug.apk.sha256
```
