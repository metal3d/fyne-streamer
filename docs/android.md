# Android

Fyne-Streamer uses GStreamer on Android like it does on the desktop, but the
packaging is different: GStreamer's official Android release only ships
**static** libraries (`.a`) and headers. There is no `libgstreamer-1.0.so` or
set of plugin `.so` files to download.

The supported way is to build one shared object, `libgstreamer_android.so`,
with the Android NDK. It contains GStreamer, GLib, GObject, the selected
plugins and their dependencies. Fyne-Streamer's `gst-purego` binding loads that
single library and resolves the GStreamer, appsink and GObject symbols from it.

Do not try to download `.so` files at runtime: besides being fragile on modern
Android, Google Play forbids downloading executable code (including `.so`
files) from outside the store. The library must be packaged in the APK.

## Prerequisites

- Go and the Fyne CLI;
- the Android SDK and NDK (`ANDROID_HOME` and `ANDROID_NDK_HOME`);
  GStreamer 1.28 is built with NDK r25c and also builds with newer NDKs such
  as r27;
- a JDK 17 or later (`JAVA_HOME` must point to a JDK with `javac`, not a JRE)
  and Gradle 8.13 to 9.5; Android Gradle Plugin 8.13 is not compatible with
  Gradle 9.6 or later;
- `curl`, `tar`, `sed`, `pkg-config`;
- about 2 GB of free disk space for the GStreamer Android tarball and its
  extracted `arm64` tree.

The official tarball is about 1 GB because it contains all four architectures,
headers and static libraries. Only one architecture is extracted during the
build.

## Build `libgstreamer_android.so`

The repository provides a script that downloads a pinned GStreamer release,
verifies its SHA256, extracts the selected architecture, writes the
`Android.mk`/`Application.mk` files and runs `ndk-build`:

```sh
export ANDROID_HOME=/path/to/android-sdk
export ANDROID_NDK_HOME=$ANDROID_HOME/ndk/27.2.12479018

./scripts/build-android-gstreamer.sh \
    --arch arm64 \
    --profile video \
    --out build/android-gstreamer
```

The output directory contains one subdirectory per Android ABI:

```text
build/android-gstreamer/
├── arm64-v8a/
│   ├── libgstreamer_android.so
│   └── libc++_shared.so
└── ca-certificates.crt
```

Two plugin profiles are available:

| profile | contents | arm64 size (`libgstreamer_android.so` + `libc++_shared.so`) |
| --- | --- | --- |
| `audio` | core elements, `app`, audio convert/resample, `playback` (`decodebin`), Ogg/Opus/Vorbis, `souphttpsrc`, `opensles`, OpenSSL GIO module | about 19 MB |
| `video` | `audio` plus video convert/scale/rate/filter, JPEG/PNG, Matroska/MP4, `libav` (H.264/AAC and other codecs) | about 33 MB |

Use `--arch x86_64`, `--arch armv7` or `--arch x86` for another ABI. Build only
the ABIs you distribute: each ABI adds its own copy of the library to the APK.

### Manual build

If you prefer to run `ndk-build` yourself, the generated project is equivalent
to this `jni/Android.mk` (the script fills in the paths and plugin list):

```make
LOCAL_PATH := $(call my-dir)

GSTREAMER_ROOT_ANDROID := /path/to/gstreamer-1.0-android-universal-1.28.10
GSTREAMER_ROOT := $(GSTREAMER_ROOT_ANDROID)/arm64
GSTREAMER_NDK_BUILD_PATH := $(GSTREAMER_ROOT)/share/gst-android/ndk-build/
GSTREAMER_JAVA_SRC_DIR := $(NDK_PROJECT_PATH)/java
GSTREAMER_ASSETS_DIR := $(NDK_PROJECT_PATH)/assets
GSTREAMER_INCLUDE_FONTS := no
GSTREAMER_INCLUDE_CA_CERTIFICATES := no
GSTREAMER_EXTRA_DEPS := gstreamer-video-1.0 gstreamer-app-1.0 gio-2.0
GSTREAMER_EXTRA_LIBS := -liconv -lssl -lcrypto
GSTREAMER_PLUGINS := coreelements app audioconvert audioresample audiotestsrc \
    volume autodetect typefindfunctions pbtypes rawparse playback ogg opus \
    audioparsers opusparse soup opensles videoconvertscale videorate \
    videotestsrc videofilter jpeg png theora vorbis matroska isomp4 \
    videoparsersbad libav
G_IO_MODULES := openssl
include $(GSTREAMER_NDK_BUILD_PATH)/gstreamer-1.0.mk
```

`jni/Application.mk`:

```make
APP_ABI := arm64-v8a
APP_PLATFORM := android-24
APP_MODULES := gstreamer_android
APP_STL := c++_shared
```

Three details are easy to miss:

- `gstreamer-app-1.0` must be in `GSTREAMER_EXTRA_DEPS`. Otherwise the linker
  hides `gst_app_sink_pull_sample` with `--exclude-libs,libgstapp-1.0.a` and
  pulling frames from an `appsink` fails at runtime even though the build
  succeeds.
- `G_IO_MODULES := openssl` needs `-lssl -lcrypto` in `GSTREAMER_EXTRA_LIBS`.
  Without them linking fails with undefined `SSL_*` and `X509_*` symbols.
- Ship `libc++_shared.so` next to `libgstreamer_android.so`. The NDK links it
  dynamically even when `APP_STL` is set to `c++_static`; without it the
  library fails to load with `dlopen failed: library "libc++_shared.so" not found`.

## Package the library in the APK with Gradle

The libraries must end up in the APK's native library directory, flat:

```text
lib/arm64-v8a/libgstreamer_android.so
lib/arm64-v8a/libc++_shared.so
lib/arm64-v8a/lib<Application>.so
```

Use a standard Gradle Android project and put the `.so` files in
`app/src/main/jniLibs/<abi>/`. Gradle then handles packaging, alignment,
signing and Android App Bundle output; nothing in Fyne has to be patched.

The repository provides a template (`scripts/android-gradle-template/`) and a
builder (`scripts/build-android-app.sh`) that:

1. copies Fyne's Java sources (`GoNativeActivity.java` and
   `FyneNotificationReceiver.java`) from the `fyne.io/fyne/v2` module cache;
2. builds the application's Go shared library with
   `go build -buildmode=c-shared` and the NDK toolchain;
3. copies `libgstreamer_android.so` and `libc++_shared.so` (building them with
   `build-android-gstreamer.sh` if needed) into `jniLibs/<abi>/`;
4. generates the Gradle project and runs `gradle assembleDebug`, or
   `gradle assembleRelease` with signing when `--release` is passed.

```sh
export ANDROID_HOME=/path/to/android-sdk
export ANDROID_NDK_HOME=$ANDROID_HOME/ndk/27.2.12479018
export JAVA_HOME=/path/to/jdk-21

./scripts/build-android-app.sh \
    --app-dir /path/to/your/app \
    --app-id org.example.app \
    --name App \
    --arch arm64 \
    --profile video \
    --gradle /path/to/gradle
```

The generated project lives in `<app-dir>/build/android-gradle` and the debug
APK in `<app-dir>/build/android/<libname>-debug.apk`. When `FyneApp.toml` is
present, its `ID`, `Name`, `Version` and `Build` values are used as defaults.

For a signed release APK, export the keystore path and credentials and pass
`--release`:

```sh
export ANDROID_KEYSTORE_FILE=/path/to/release.p12
export ANDROID_KEYSTORE_PASSWORD='...'
export ANDROID_KEY_ALIAS=myapp
export ANDROID_KEY_PASSWORD='...'

./scripts/build-android-app.sh \
    --app-dir /path/to/your/app \
    --arch arm64 \
    --profile video \
    --gradle /path/to/gradle \
    --release
```

The signed APK is copied to `<app-dir>/build/android/<libname>-release.apk`.
The script fails early when a release build misses the keystore path, alias or
passwords.

### The Gradle project

The template is a regular Android project:

```text
build/android-gradle/
├── settings.gradle.kts
├── build.gradle.kts
├── gradle.properties
├── local.properties
└── app/
    ├── build.gradle.kts
    └── src/main/
        ├── AndroidManifest.xml
        ├── java/org/golang/app/
        │   ├── GoNativeActivity.java
        │   └── FyneNotificationReceiver.java
        ├── jniLibs/arm64-v8a/
        │   ├── libApp.so
        │   ├── libgstreamer_android.so
        │   └── libc++_shared.so
        └── res/drawable/icon.png
```

`app/build.gradle.kts` is intentionally minimal:

```kotlin
plugins {
    id("com.android.application")
}

android {
    namespace = "org.example.app"
    compileSdk = 35

    defaultConfig {
        applicationId = "org.example.app"
        minSdk = 24
        targetSdk = 35
        versionCode = 1
        versionName = "0.1.0"
    }

    signingConfigs {
        val releaseStoreFile = System.getenv("ANDROID_KEYSTORE_FILE")
        if (!releaseStoreFile.isNullOrEmpty()) {
            create("release") {
                storeFile = file(releaseStoreFile)
                storePassword = System.getenv("ANDROID_KEYSTORE_PASSWORD")
                keyAlias = System.getenv("ANDROID_KEY_ALIAS")
                keyPassword = System.getenv("ANDROID_KEY_PASSWORD")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.findByName("release")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
```

The manifest keeps Fyne's `org.golang.app.GoNativeActivity` and the
`android.app.lib_name` metadata pointing at the sanitized Go library name.
The Go shared library is built with the NDK compiler for the target ABI:

```sh
GOOS=android GOARCH=arm64 CGO_ENABLED=1 \
CC="$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android24-clang" \
CXX="$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android24-clang++" \
go build -buildmode=c-shared -o libApp.so .
```

The release build type is already configured. The Gradle project reads the
signing settings from the `ANDROID_KEYSTORE_FILE`, `ANDROID_KEYSTORE_PASSWORD`,
`ANDROID_KEY_ALIAS` and `ANDROID_KEY_PASSWORD` environment variables, so
`--release` runs `assembleRelease` with a signed APK. For an Android App
Bundle, run `gradle bundleRelease` in the generated project with the same
variables set. The GStreamer libraries and the Go library are already in
`src/main/jniLibs/<abi>/`, so they are included in the AAB without any
post-processing step.

## Runtime behaviour

`gst-purego` looks for `libgstreamer_android.so` first on Android, then for
the desktop names. Because the single library exports GStreamer, appsink and
GObject symbols, the binding resolves all of them from the same handle. No
`gst.UseBundle` call is required for the static build.

On Android, `gst.Init` also fills in two defaults when they are not already
set:

- `GST_REGISTRY` points under the application's `FILESDIR` (or `TMPDIR`) so
  GStreamer has a writable registry path;
- `GST_REGISTRY_FORK=no` makes plugin registration happen in-process, because
  the APK contains no `gst-plugin-scanner` executable.

The `audio` profile includes the `opensles` plugin: `autoaudiosink` and
`autoaudiosrc` use `openslessink`/`openslessrc` for playback and recording.
The `video` profile also includes `libav` for software decoding of common
H.264/AAC files; remove it and select smaller plugins if your application only
needs a limited set of formats.

### HTTPS and CA certificates

The static build includes the OpenSSL GIO module, but GStreamer still needs a
CA bundle to validate TLS certificates. The build script copies GStreamer's
`ca-certificates.crt` to the output root. Ship it with the application, copy it
to a path the application can read (for example under `FILESDIR`) and set
`CA_CERTIFICATES` to that path **before** `gst.Init`:

```go
os.Setenv("CA_CERTIFICATES", filepath.Join(filesDir, "ca-certificates.crt"))
```

Without a CA bundle, `souphttpsrc` fails with a TLS verification error even
though the HTTPS request reaches the server.

### Checking the build

Before installing, check that the shared object exports what the binding
needs:

```sh
"$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin/llvm-nm" \
    -D --defined-only libgstreamer_android.so | \
    grep -E 'gst_init$|gst_parse_launch$|gst_app_sink_pull_sample$|g_object_get_property$'
```

All four symbols must be present. Then install the APK on a device and check
that `gst.Available()` is true and `gst.Version()` reports the expected
version. A quick device smoke test can build an audio pipeline with
`audiotestsrc ! audioconvert ! audioresample ! opusenc ! oggmux ! filesink`
and a video pipeline ending in `jpegenc ! appsink`, pull one sample and verify
the bytes.

## Troubleshooting

- `dlopen failed: library "libc++_shared.so" not found`: copy
  `libc++_shared.so` from the NDK output into `lib/<abi>/`.
- `undefined symbol: gst_app_sink_pull_sample` or an empty appsink at runtime:
  add `gstreamer-app-1.0` to `GSTREAMER_EXTRA_DEPS`.
- Undefined `SSL_*`, `X509_*` or `CRYPTO_*` symbols at link time: add
  `-lssl -lcrypto` to `GSTREAMER_EXTRA_LIBS` when `G_IO_MODULES := openssl`.
- `dlopen failed: cannot locate symbol` for a system library: check the
  minimum API level; GStreamer 1.28 targets Android API 24 (`APP_PLATFORM :=
  android-24`).
- APK too large: use the `audio` profile, or trim the plugin list to the
  elements your pipelines actually use. Each ABI carries its own copy of the
  library, so build only the ABIs you ship.
- `INSTALL_FAILED_UPDATE_INCOMPATIBLE`: the APK was re-signed with a different
  key; uninstall the previous build first.

## Licensing

GStreamer is LGPL; its plugins carry different licenses (some are GPL, and
`libav` pulls FFmpeg libraries). Include the notices and licence texts shipped
in the GStreamer Android tarball (`share/licenses/`) and satisfy the LGPL
requirements for the libraries you redistribute.
