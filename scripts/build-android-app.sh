#!/bin/sh
# Build a Fyne Android APK with Gradle and package GStreamer's
# libgstreamer_android.so in src/main/jniLibs.
#
# Usage:
#   scripts/build-android-app.sh --app-dir DIR --app-id org.example.app [options]
#
# Options:
#   --app-dir DIR           Go application directory (default: .)
#   --app-id ID             Android application ID (default: FyneApp.toml or org.example.app)
#   --name NAME             application name (default: FyneApp.toml or directory name)
#   --version NAME          versionName (default: FyneApp.toml or 0.1.0)
#   --build N               versionCode (default: FyneApp.toml or 1)
#   --arch arm64|x86_64|armv7|x86   target ABI (default: arm64)
#   --profile audio|video   GStreamer plugin profile (default: video)
#   --gstreamer-libs DIR    directory with libgstreamer_android.so and libc++_shared.so
#                           (default: build it with build-android-gstreamer.sh)
#   --gstreamer-out DIR     output directory for build-android-gstreamer.sh
#                           (default: <app-dir>/build/android-gstreamer)
#   --project-dir DIR       generated Gradle project (default: <app-dir>/build/android-gradle)
#   --out DIR               output directory for the APK (default: <app-dir>/build/android)
#   --icon FILE             application icon (default: <app-dir>/Icon.png if present)
#   --tags TAGS             Go build tags, comma separated
#   --gradle PATH           Gradle executable (default: $GRADLE or gradle in PATH)
#   --release               build and sign a release APK instead of debug;
#                           requires ANDROID_KEYSTORE_FILE (PKCS12/JKS path),
#                           ANDROID_KEYSTORE_PASSWORD, ANDROID_KEY_ALIAS and
#                           ANDROID_KEY_PASSWORD in the environment
#   --keep                  keep the generated Gradle project (default: keep it)
#
# Requirements: Go, Android SDK, Android NDK (ANDROID_HOME and ANDROID_NDK_HOME),
# Java 17+, and Gradle 8.13+ (or 9.x) with network access on the first run for
# the Android Gradle Plugin.

set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
TEMPLATE_DIR=$SCRIPT_DIR/android-gradle-template

APP_DIR=.
APP_ID=
NAME=
VERSION=
BUILD=
ARCH=arm64
PROFILE=video
GSTREAMER_LIBS=
GSTREAMER_OUT=
PROJECT_DIR=
OUT_DIR=
ICON=
TAGS=
GRADLE=${GRADLE:-}
BUILD_TYPE=debug
KEEP=yes

while [ $# -gt 0 ]; do
	case "$1" in
	--app-dir) APP_DIR=$2; shift 2 ;;
	--app-id) APP_ID=$2; shift 2 ;;
	--name) NAME=$2; shift 2 ;;
	--version) VERSION=$2; shift 2 ;;
	--build) BUILD=$2; shift 2 ;;
	--arch) ARCH=$2; shift 2 ;;
	--profile) PROFILE=$2; shift 2 ;;
	--gstreamer-libs) GSTREAMER_LIBS=$2; shift 2 ;;
	--gstreamer-out) GSTREAMER_OUT=$2; shift 2 ;;
	--project-dir) PROJECT_DIR=$2; shift 2 ;;
	--out) OUT_DIR=$2; shift 2 ;;
	--icon) ICON=$2; shift 2 ;;
	--tags) TAGS=$2; shift 2 ;;
	--gradle) GRADLE=$2; shift 2 ;;
	--release) BUILD_TYPE=release; shift ;;
	--keep) KEEP=yes; shift ;;
	-h|--help)
		sed -n '2,33p' "$0" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*)
		echo "unknown option: $1" >&2
		exit 2
		;;
	esac
done

case "$ARCH" in
arm64) ABI=arm64-v8a; GOARCH=arm64; CLANG_TARGET=aarch64-linux-android ;;
x86_64) ABI=x86_64; GOARCH=amd64; CLANG_TARGET=x86_64-linux-android ;;
armv7) ABI=armeabi-v7a; GOARCH=arm; CLANG_TARGET=armv7a-linux-androideabi ;;
x86) ABI=x86; GOARCH=386; CLANG_TARGET=i686-linux-android ;;
*) echo "unsupported arch: $ARCH (use arm64, x86_64, armv7 or x86)" >&2; exit 2 ;;
esac

SDK=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}
NDK=${ANDROID_NDK_HOME:-}
if [ -z "$SDK" ] || [ ! -d "$SDK" ]; then
	echo "ANDROID_HOME or ANDROID_SDK_ROOT must point to the Android SDK" >&2
	exit 2
fi
if [ -z "$NDK" ] || [ ! -d "$NDK" ]; then
	echo "ANDROID_NDK_HOME must point to the Android NDK" >&2
	exit 2
fi
if [ ! -d "$APP_DIR" ]; then
	echo "application directory not found: $APP_DIR" >&2
	exit 2
fi
APP_DIR=$(CDPATH= cd -- "$APP_DIR" && pwd)
if [ ! -f "$APP_DIR/go.mod" ]; then
	echo "no go.mod in $APP_DIR" >&2
	exit 2
fi

# Read simple defaults from FyneApp.toml when present.
fyne_value() {
	[ -f "$APP_DIR/FyneApp.toml" ] || return 0
	sed -n "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*\"\{0,1\}\([^\"]*\)\"\{0,1\}[[:space:]]*$/\1/p" "$APP_DIR/FyneApp.toml" | head -1
}
if [ -z "$APP_ID" ]; then APP_ID=$(fyne_value ID); fi
if [ -z "$NAME" ]; then NAME=$(fyne_value Name); fi
if [ -z "$VERSION" ]; then VERSION=$(fyne_value Version); fi
if [ -z "$BUILD" ]; then BUILD=$(fyne_value Build); fi
if [ -z "$APP_ID" ]; then APP_ID=org.example.app; fi
if [ -z "$NAME" ]; then NAME=$(basename "$APP_DIR"); fi
if [ -z "$VERSION" ]; then VERSION=0.1.0; fi
if [ -z "$BUILD" ]; then BUILD=1; fi

if [ -z "$PROJECT_DIR" ]; then PROJECT_DIR=$APP_DIR/build/android-gradle; fi
if [ -z "$OUT_DIR" ]; then OUT_DIR=$APP_DIR/build/android; fi
if [ -z "$GSTREAMER_OUT" ]; then GSTREAMER_OUT=$APP_DIR/build/android-gstreamer; fi

if [ -z "$GRADLE" ]; then
	if command -v gradle >/dev/null 2>&1; then
		GRADLE=gradle
	else
		echo "gradle not found; pass --gradle /path/to/gradle or install Gradle 8.13+" >&2
		exit 2
	fi
fi
if ! command -v "$GRADLE" >/dev/null 2>&1 && [ ! -x "$GRADLE" ]; then
	echo "gradle executable not found: $GRADLE" >&2
	exit 2
fi
for tool in go sed cp; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "required tool not found: $tool" >&2
		exit 2
	fi
done
if [ -n "${JAVA_HOME:-}" ] && [ ! -x "$JAVA_HOME/bin/javac" ]; then
	echo "JAVA_HOME does not point to a JDK with javac: $JAVA_HOME" >&2
	exit 2
fi
if [ -z "${JAVA_HOME:-}" ] && ! command -v javac >/dev/null 2>&1; then
	echo "a JDK 17+ is required; set JAVA_HOME to a JDK (not a JRE)" >&2
	exit 2
fi
if [ "$BUILD_TYPE" = release ]; then
	if [ -z "${ANDROID_KEYSTORE_FILE:-}" ] || [ ! -f "$ANDROID_KEYSTORE_FILE" ]; then
		echo "ANDROID_KEYSTORE_FILE must point to the release keystore" >&2
		exit 2
	fi
	ANDROID_KEYSTORE_FILE=$(CDPATH= cd -- "$(dirname -- "$ANDROID_KEYSTORE_FILE")" && pwd)/$(basename -- "$ANDROID_KEYSTORE_FILE")
	export ANDROID_KEYSTORE_FILE
	for var in ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_ALIAS ANDROID_KEY_PASSWORD; do
		eval "value=\${$var:-}"
		if [ -z "$value" ]; then
			echo "$var must be set for a release build" >&2
			exit 2
		fi
	done
fi

# Build or locate GStreamer libraries.
if [ -z "$GSTREAMER_LIBS" ]; then
	GSTREAMER_LIBS=$GSTREAMER_OUT/$ABI
	if [ ! -f "$GSTREAMER_LIBS/libgstreamer_android.so" ]; then
		echo "building GStreamer Android library ($PROFILE, $ABI)..."
		"$SCRIPT_DIR/build-android-gstreamer.sh" \
			--arch "$ARCH" \
			--profile "$PROFILE" \
			--ndk "$NDK" \
			--out "$GSTREAMER_OUT"
	fi
fi
if [ ! -f "$GSTREAMER_LIBS/libgstreamer_android.so" ]; then
	echo "libgstreamer_android.so not found in $GSTREAMER_LIBS" >&2
	exit 2
fi

LIB_NAME=$(printf '%s' "$NAME" | sed 's/[^A-Za-z0-9_]/_/g')
case "$LIB_NAME" in
[0-9]*) LIB_NAME=g$LIB_NAME ;;
esac
if [ -z "$LIB_NAME" ]; then LIB_NAME=gapp; fi

if [ -z "$ICON" ] && [ -f "$APP_DIR/Icon.png" ]; then ICON=$APP_DIR/Icon.png; fi
if [ -n "$ICON" ] && [ ! -f "$ICON" ]; then
	echo "icon not found: $ICON" >&2
	exit 2
fi

rm -rf "$PROJECT_DIR"
mkdir -p "$PROJECT_DIR/app/src/main/java/org/golang/app" \
	"$PROJECT_DIR/app/src/main/jniLibs/$ABI" \
	"$PROJECT_DIR/app/src/main/res/drawable"

cp "$TEMPLATE_DIR/settings.gradle.kts" "$PROJECT_DIR/settings.gradle.kts"
cp "$TEMPLATE_DIR/build.gradle.kts" "$PROJECT_DIR/build.gradle.kts"
cp "$TEMPLATE_DIR/gradle.properties" "$PROJECT_DIR/gradle.properties"
cp "$TEMPLATE_DIR/app/build.gradle.kts" "$PROJECT_DIR/app/build.gradle.kts"
cp "$TEMPLATE_DIR/app/src/main/AndroidManifest.xml" "$PROJECT_DIR/app/src/main/AndroidManifest.xml"

# Java sources are shipped by Fyne's Go module; copy them from the module cache.
FYNE_DIR=$(cd "$APP_DIR" && go list -m -f '{{.Dir}}' fyne.io/fyne/v2)
if [ -z "$FYNE_DIR" ] || [ ! -d "$FYNE_DIR" ]; then
	echo "cannot find fyne.io/fyne/v2 module directory" >&2
	exit 2
fi
for java in GoNativeActivity.java FyneNotificationReceiver.java; do
	if [ ! -f "$FYNE_DIR/internal/driver/mobile/app/$java" ]; then
		echo "Fyne source not found: $FYNE_DIR/internal/driver/mobile/app/$java" >&2
		exit 2
	fi
	cp "$FYNE_DIR/internal/driver/mobile/app/$java" \
		"$PROJECT_DIR/app/src/main/java/org/golang/app/$java"
done

if [ -n "$ICON" ]; then
	cp "$ICON" "$PROJECT_DIR/app/src/main/res/drawable/icon.png"
	MANIFEST_ICON=@drawable/icon
else
	MANIFEST_ICON=@android:drawable/ic_menu_play_clip
fi

replace_placeholders() {
	file=$1
	sed -i \
		-e "s|@PROJECT_NAME@|$PROJECT_NAME|g" \
		-e "s|@APP_ID@|$APP_ID|g" \
		-e "s|@APP_NAME@|$NAME|g" \
		-e "s|@LIB_NAME@|$LIB_NAME|g" \
		-e "s|@VERSION_NAME@|$VERSION|g" \
		-e "s|@VERSION_CODE@|$BUILD|g" \
		-e "s|@ICON@|$MANIFEST_ICON|g" \
		-e "s|@COMPILE_SDK@|35|g" \
		-e "s|@MIN_SDK@|24|g" \
		-e "s|@TARGET_SDK@|35|g" \
		"$file"
}
PROJECT_NAME=$(printf '%s' "$NAME" | sed 's/[^A-Za-z0-9_]/_/g')
replace_placeholders "$PROJECT_DIR/settings.gradle.kts"
replace_placeholders "$PROJECT_DIR/app/build.gradle.kts"
replace_placeholders "$PROJECT_DIR/app/src/main/AndroidManifest.xml"

# local.properties points Gradle at the SDK without requiring an IDE.
printf 'sdk.dir=%s\n' "$SDK" > "$PROJECT_DIR/local.properties"

# Build the Go shared library for the requested ABI.
HOST_PREBUILT=$(find "$NDK/toolchains/llvm/prebuilt" -maxdepth 1 -mindepth 1 -type d 2>/dev/null | head -1)
if [ -z "$HOST_PREBUILT" ]; then
	echo "LLVM toolchain not found under $NDK/toolchains/llvm/prebuilt" >&2
	exit 2
fi
CC=$HOST_PREBUILT/bin/${CLANG_TARGET}24-clang
CXX=$HOST_PREBUILT/bin/${CLANG_TARGET}24-clang++
if [ ! -x "$CC" ] || [ ! -x "$CXX" ]; then
	echo "Android compiler not found: $CC" >&2
	exit 2
fi
GO_LIB=$PROJECT_DIR/app/src/main/jniLibs/$ABI/lib$LIB_NAME.so
echo "building Go shared library for $ABI..."
(
	cd "$APP_DIR"
	set -- env GOOS=android GOARCH="$GOARCH" CGO_ENABLED=1 CC="$CC" CXX="$CXX"
	if [ "$GOARCH" = arm ]; then set -- "$@" GOARM=7; fi
	if [ -n "$TAGS" ]; then
		"$@" go build -buildmode=c-shared -tags "$TAGS" -o "$GO_LIB" .
	else
		"$@" go build -buildmode=c-shared -o "$GO_LIB" .
	fi
)
rm -f "${GO_LIB%.so}.h"

cp "$GSTREAMER_LIBS"/*.so "$PROJECT_DIR/app/src/main/jniLibs/$ABI/"

echo "running Gradle ($BUILD_TYPE)..."
if [ "$BUILD_TYPE" = release ]; then
	GRADLE_TASK=assembleRelease
	APK=$PROJECT_DIR/app/build/outputs/apk/release/app-release.apk
else
	GRADLE_TASK=assembleDebug
	APK=$PROJECT_DIR/app/build/outputs/apk/debug/app-debug.apk
fi
"$GRADLE" -p "$PROJECT_DIR" "$GRADLE_TASK" --console=plain --no-daemon

if [ ! -f "$APK" ]; then
	echo "Gradle did not produce $APK" >&2
	exit 2
fi
mkdir -p "$OUT_DIR"
OUT_APK=$OUT_DIR/$LIB_NAME-$BUILD_TYPE.apk
cp "$APK" "$OUT_APK"

if [ "$KEEP" != yes ]; then
	rm -rf "$PROJECT_DIR"
fi

echo "APK: $OUT_APK"
ls -lh "$OUT_APK"
