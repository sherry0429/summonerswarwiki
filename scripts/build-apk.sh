#!/usr/bin/env bash
set -euo pipefail

VARIANT="debug"
VERSION="${SW_VERSION:-0.1.0}"
VERSION_CODE="${SW_VERSION_CODE:-1}"

usage() {
    cat <<'EOF'
Usage: scripts/build-apk.sh [--variant debug|release] [--version X.Y.Z] [--version-code N]

Builds the Android client in apk-src and copies the APK plus a SHA-256 file into dist/.
Release signing uses ANDROID_KEYSTORE_PATH / ANDROID_KEYSTORE_PASSWORD / ANDROID_KEY_ALIAS /
ANDROID_KEY_PASSWORD when set; otherwise the release build falls back to the debug key.
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --variant)
            VARIANT="${2:-}"
            shift 2
            ;;
        --version)
            VERSION="${2:-}"
            shift 2
            ;;
        --version-code)
            VERSION_CODE="${2:-}"
            shift 2
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "Unknown argument: $1" >&2
            usage >&2
            exit 2
            ;;
    esac
done

case "$VARIANT" in
    debug) TASK="assembleDebug" ;;
    release) TASK="assembleRelease" ;;
    *)
        echo "--variant must be debug or release" >&2
        exit 2
        ;;
esac

if ! [[ "$VERSION_CODE" =~ ^[0-9]+$ ]]; then
    echo "--version-code must be an integer" >&2
    exit 2
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PROJECT="$ROOT/apk-src"
SDK_DEFAULT="$HOME/android-sdk"

if [[ -z "${JAVA_HOME:-}" || ! -x "${JAVA_HOME}/bin/java" ]]; then
    if [[ -x "/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home/bin/java" ]]; then
        export JAVA_HOME="/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home"
    else
        JAVA_FROM_TOOL="$(/usr/libexec/java_home -v 17 2>/dev/null || true)"
        if [[ -n "$JAVA_FROM_TOOL" && -x "$JAVA_FROM_TOOL/bin/java" ]]; then
            export JAVA_HOME="$JAVA_FROM_TOOL"
        else
            echo "JDK 17 not found. Install one and set JAVA_HOME." >&2
            exit 1
        fi
    fi
fi

if [[ -z "${ANDROID_HOME:-}" && -d "$SDK_DEFAULT" ]]; then
    export ANDROID_HOME="$SDK_DEFAULT"
fi
if [[ -z "${ANDROID_HOME:-}" || ! -d "${ANDROID_HOME}/platforms/android-35" ]]; then
    echo "Android SDK platform 35 not found. Set ANDROID_HOME (for example $SDK_DEFAULT)." >&2
    exit 1
fi
export ANDROID_SDK_ROOT="$ANDROID_HOME"

cd "$PROJECT"
echo "Building $TASK (versionName=$VERSION, versionCode=$VERSION_CODE, JAVA_HOME=$JAVA_HOME)"
./gradlew --no-daemon --console=plain \
    -PswVersionName="$VERSION" \
    -PswVersionCode="$VERSION_CODE" \
    "$TASK"

APK_DIR="$PROJECT/app/build/outputs/apk/$VARIANT"
APK_SOURCE="$(ls -1 "$APK_DIR"/*.apk 2>/dev/null | head -n 1 || true)"
if [[ -z "$APK_SOURCE" || ! -f "$APK_SOURCE" ]]; then
    echo "APK not found under $APK_DIR" >&2
    exit 1
fi

mkdir -p "$ROOT/dist"
APK_NAME="sw-helper-${VERSION}-${VARIANT}.apk"
APK_OUT="$ROOT/dist/$APK_NAME"
cp "$APK_SOURCE" "$APK_OUT"

if command -v shasum >/dev/null 2>&1; then
    (cd "$ROOT/dist" && shasum -a 256 "$APK_NAME" > "$APK_NAME.sha256")
elif command -v sha256sum >/dev/null 2>&1; then
    (cd "$ROOT/dist" && sha256sum "$APK_NAME" > "$APK_NAME.sha256")
else
    echo "Warning: neither shasum nor sha256sum found; skipping checksum." >&2
fi

echo "APK:      $APK_OUT"
if [[ -f "$APK_OUT.sha256" ]]; then
    echo "Checksum: $APK_OUT.sha256"
fi
