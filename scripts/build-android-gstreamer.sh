#!/bin/sh
# Build the GStreamer Android SDK into a single libgstreamer_android.so.
#
# The official GStreamer Android tarball only contains static archives (.a):
# libgstreamer_android.so is generated at build time by ndk-build and bundles
# GStreamer, GLib, GObject, the selected plugins and their dependencies.
#
# Usage:
#   scripts/build-android-gstreamer.sh [options]
#
# Options:
#   --arch arm64|x86_64|armv7|x86   target ABI (default: arm64)
#   --profile audio|video           plugin set (default: video)
#   --version 1.28.10               GStreamer release (default: 1.28.10)
#   --ndk DIR                       Android NDK root ($ANDROID_NDK_HOME)
#   --out DIR                       output directory (default: build/android-gstreamer)
#   --cache DIR                     download/build cache (default: $XDG_CACHE_HOME/fyne-streamer/android)
#   --keep-build                    keep the ndk-build project directory

set -eu

ARCH=arm64
PROFILE=video
GST_VERSION=1.28.10
NDK=${ANDROID_NDK_HOME:-}
OUT=build/android-gstreamer
CACHE=${XDG_CACHE_HOME:-${HOME:-/tmp}/.cache}/fyne-streamer/android
KEEP_BUILD=no

while [ $# -gt 0 ]; do
	case "$1" in
	--arch) ARCH=$2; shift 2 ;;
	--profile) PROFILE=$2; shift 2 ;;
	--version) GST_VERSION=$2; shift 2 ;;
	--ndk) NDK=$2; shift 2 ;;
	--out) OUT=$2; shift 2 ;;
	--cache) CACHE=$2; shift 2 ;;
	--keep-build) KEEP_BUILD=yes; shift ;;
	-h|--help)
		sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*)
		echo "unknown option: $1" >&2
		exit 2
		;;
	esac
done

case "$ARCH" in
arm64) GST_ARCH=arm64; ABI=arm64-v8a ;;
x86_64) GST_ARCH=x86_64; ABI=x86_64 ;;
armv7) GST_ARCH=armv7; ABI=armeabi-v7a ;;
x86) GST_ARCH=x86; ABI=x86 ;;
*) echo "unsupported arch: $ARCH (use arm64, x86_64, armv7 or x86)" >&2; exit 2 ;;
esac

case "$PROFILE" in
audio)
	PLUGINS="coreelements app audioconvert audioresample audiotestsrc volume autodetect typefindfunctions pbtypes rawparse playback ogg opus audioparsers opusparse soup opensles"
	;;
video)
	PLUGINS="coreelements app audioconvert audioresample audiotestsrc volume autodetect typefindfunctions pbtypes rawparse playback ogg opus audioparsers opusparse soup opensles videoconvertscale videorate videotestsrc videofilter jpeg png theora vorbis matroska isomp4 videoparsersbad libav"
	;;
*)
	echo "unsupported profile: $PROFILE (use audio or video)" >&2
	exit 2
	;;
esac

if [ -z "$NDK" ]; then
	echo "ANDROID_NDK_HOME is not set and --ndk was not given" >&2
	exit 2
fi
if [ ! -x "$NDK/ndk-build" ]; then
	echo "ndk-build not found under $NDK" >&2
	exit 2
fi
for tool in curl tar sed pkg-config; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "required tool not found: $tool" >&2
		exit 2
	fi
done

TARBALL=gstreamer-1.0-android-universal-$GST_VERSION.tar.xz
BASE_URL=https://gstreamer.freedesktop.org/data/pkg/android/$GST_VERSION

mkdir -p "$CACHE" "$OUT/$ABI"
TARBALL_PATH=$CACHE/$TARBALL

if [ ! -f "$TARBALL_PATH" ]; then
	echo "downloading $TARBALL (about 1 GB, contains all ABIs)..."
	curl -fL --retry 3 -o "$TARBALL_PATH.part" "$BASE_URL/$TARBALL"
	mv "$TARBALL_PATH.part" "$TARBALL_PATH"
fi

if [ ! -f "$TARBALL_PATH.sha256sum" ]; then
	curl -fsSL -o "$TARBALL_PATH.sha256sum" "$BASE_URL/$TARBALL.sha256sum"
fi
echo "verifying checksum..."
(cd "$CACHE" && sha256sum -c "$(basename "$TARBALL_PATH.sha256sum")" >/dev/null)

GST_ROOT=$CACHE/gstreamer-1.0-android-$GST_VERSION
if [ ! -d "$GST_ROOT/$GST_ARCH/lib" ]; then
	echo "extracting $GST_ARCH..."
	mkdir -p "$GST_ROOT/$GST_ARCH"
	tar -xJf "$TARBALL_PATH" -C "$GST_ROOT/$GST_ARCH" --strip-components=1 "$GST_ARCH/"
fi

BUILD_DIR=$CACHE/build-$GST_VERSION-$ARCH-$PROFILE
rm -rf "$BUILD_DIR"
mkdir -p "$BUILD_DIR/jni"

cat > "$BUILD_DIR/jni/Android.mk" <<'EOF'
LOCAL_PATH := $(call my-dir)

GSTREAMER_ROOT_ANDROID := @GST_ROOT@
GSTREAMER_ROOT := $(GSTREAMER_ROOT_ANDROID)/@GST_ARCH@
GSTREAMER_NDK_BUILD_PATH := $(GSTREAMER_ROOT)/share/gst-android/ndk-build/
GSTREAMER_JAVA_SRC_DIR := $(NDK_PROJECT_PATH)/java
GSTREAMER_ASSETS_DIR := $(NDK_PROJECT_PATH)/assets
GSTREAMER_INCLUDE_FONTS := no
GSTREAMER_INCLUDE_CA_CERTIFICATES := no
GSTREAMER_EXTRA_DEPS := gstreamer-video-1.0 gstreamer-app-1.0 gio-2.0
GSTREAMER_EXTRA_LIBS := -liconv -lssl -lcrypto
GSTREAMER_PLUGINS := @PLUGINS@
G_IO_MODULES := openssl
include $(GSTREAMER_NDK_BUILD_PATH)/gstreamer-1.0.mk
EOF

cat > "$BUILD_DIR/jni/Application.mk" <<EOF
APP_ABI := $ABI
APP_PLATFORM := android-24
APP_MODULES := gstreamer_android
APP_STL := c++_shared
EOF

sed -i \
	-e "s|@GST_ROOT@|$GST_ROOT|g" \
	-e "s|@GST_ARCH@|$GST_ARCH|g" \
	-e "s|@PLUGINS@|$PLUGINS|g" \
	"$BUILD_DIR/jni/Android.mk"

echo "building libgstreamer_android.so ($PROFILE, $ABI)..."
(
	cd "$BUILD_DIR"
	"$NDK/ndk-build" \
		NDK_PROJECT_PATH="$BUILD_DIR" \
		APP_BUILD_SCRIPT="$BUILD_DIR/jni/Android.mk" \
		NDK_APPLICATION_MK="$BUILD_DIR/jni/Application.mk" \
		> "$BUILD_DIR/ndk-build.log" 2>&1
) || {
	tail -80 "$BUILD_DIR/ndk-build.log" >&2
	exit 1
}

cp "$BUILD_DIR/libs/$ABI/libgstreamer_android.so" "$OUT/$ABI/libgstreamer_android.so"
if [ -f "$BUILD_DIR/libs/$ABI/libc++_shared.so" ]; then
	cp "$BUILD_DIR/libs/$ABI/libc++_shared.so" "$OUT/$ABI/libc++_shared.so"
fi
if [ -f "$GST_ROOT/$GST_ARCH/etc/ssl/certs/ca-certificates.crt" ]; then
	cp "$GST_ROOT/$GST_ARCH/etc/ssl/certs/ca-certificates.crt" "$OUT/ca-certificates.crt"
fi

if [ "$KEEP_BUILD" != yes ]; then
	rm -rf "$BUILD_DIR"
fi

echo "done:"
ls -lh "$OUT/$ABI"
