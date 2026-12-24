import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "com.azurenigmas.intercut"
    compileSdk = 36

    defaultConfig {
        applicationId = "com.azurenigmas.intercut"
        minSdk = 31
        targetSdk = 36
        versionCode = 2
        testInstrumentationRunner = "com.azurenigmas.intercut.media.AudioCheck"
        versionName = "0.1.0-beta.3"

        ndk {
            abiFilters += "arm64-v8a"
        }
    }

    buildTypes {
        debug {
            applicationIdSuffix = ".debug"
            isMinifyEnabled = false
        }
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    packaging {
        jniLibs {
            // Extract the standalone probe to the executable nativeLibraryDir.
            useLegacyPackaging = true
            keepDebugSymbols += "**/libintercut.so"
        }
        resources {
            excludes += setOf(
                "/META-INF/{AL2.0,LGPL2.1}",
                "/META-INF/DEPENDENCIES",
                "DebugProbesKt.bin"
            )
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_17)
        freeCompilerArgs.add("-Xannotation-default-target=param-property")
    }
}

dependencies {
    implementation("androidx.media3:media3-exoplayer:1.11.1")
    implementation("androidx.media3:media3-exoplayer-hls:1.11.1")
    implementation("androidx.core:core-ktx:1.16.0")
    implementation("androidx.activity:activity-ktx:1.10.1")
    implementation("androidx.dynamicanimation:dynamicanimation:1.1.0")
    implementation("androidx.recyclerview:recyclerview:1.2.1")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.9.4")
    implementation("androidx.webkit:webkit:1.14.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
}

// Keep the Android catalog in sync with the desktop embed without shipping the shell.
val copyRoster by tasks.registering(Copy::class) {
    from("../../internal/ui/shell/roster.example.json")
    into(layout.buildDirectory.dir("generated/roster"))
}
android.sourceSets["main"].assets.srcDir(layout.buildDirectory.dir("generated/roster"))
tasks.named("preBuild").configure { dependsOn(copyRoster) }

// Android can execute the packaged PIE from nativeLibraryDir. No JNI/CGO required.
val probeDir = layout.buildDirectory.dir("generated/probe")
val buildProbe by tasks.registering(Exec::class) {
    workingDir = rootDir.parentFile
    val binary = probeDir.get().file("arm64-v8a/libintercut.so").asFile
    inputs.files(fileTree("../../cmd/android-probe"), fileTree("../../internal/content"), fileTree("../../internal/align"), file("../../go.sum"), file("../../go.mod"))
    outputs.file(binary)
    environment("CGO_ENABLED", "0")
    environment("GOARCH", "arm64")
    environment("GOOS", "android")
    environment("GOWORK", "off")
    commandLine("go", "build", "-trimpath", "-ldflags=-s -w", "-o", binary, "./cmd/android-probe")
}
android.sourceSets["main"].jniLibs.srcDir(probeDir)
tasks.named("preBuild").configure { dependsOn(buildProbe) }
