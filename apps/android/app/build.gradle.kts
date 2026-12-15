import java.util.Properties

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.compose.compiler)
    alias(libs.plugins.kotlin.serialization)
    alias(libs.plugins.ksp)
}

// FCM: the official build reads these from ~/.gradle/gradle.properties or
// -P flags (see README.md). Without them the app works but gets no pushes.
fun prop(name: String) = (project.findProperty(name) as String?) ?: ""

// The Play upload key, never in git (see play/README.md): keystore.properties
// next to settings.gradle.kts, or MAILSAIL_UPLOAD_* in the environment (CI).
// Without either, release builds are unsigned.
val uploadKey: Map<String, String>? = rootProject.file("keystore.properties").takeIf { it.exists() }?.let { f ->
    val p = Properties().apply { f.inputStream().use { load(it) } }
    mapOf("storeFile" to rootProject.file(p.getProperty("storeFile")).path, "storePassword" to p.getProperty("storePassword"),
        "keyAlias" to p.getProperty("keyAlias"), "keyPassword" to p.getProperty("keyPassword"))
} ?: System.getenv("MAILSAIL_UPLOAD_KEYSTORE")?.takeIf { it.isNotEmpty() }?.let {
    mapOf("storeFile" to it, "storePassword" to System.getenv("MAILSAIL_UPLOAD_STORE_PASSWORD").orEmpty(),
        "keyAlias" to (System.getenv("MAILSAIL_UPLOAD_KEY_ALIAS") ?: "upload"),
        "keyPassword" to (System.getenv("MAILSAIL_UPLOAD_KEY_PASSWORD") ?: System.getenv("MAILSAIL_UPLOAD_STORE_PASSWORD").orEmpty()))
}

android {
    namespace = "app.mailsail.android"
    compileSdk = 37

    defaultConfig {
        applicationId = "app.mailsail.android"
        minSdk = 29
        targetSdk = 36
        // play/release.sh passes the next version code Play will take; the
        // version name is bumped here by hand, like the iOS app's.
        versionCode = prop("mailsail.versionCode").ifEmpty { "2" }.toInt()
        versionName = "1.0.4"
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
        testInstrumentationRunnerArguments["MAILSAIL_TEST_SERVER"] = prop("mailsailTestServer").ifEmpty { "http://localhost:8765" }
        buildConfigField("String", "FCM_PROJECT_ID", "\"${prop("mailsail.fcm.projectId")}\"")
        buildConfigField("String", "FCM_APP_ID", "\"${prop("mailsail.fcm.appId")}\"")
        buildConfigField("String", "FCM_API_KEY", "\"${prop("mailsail.fcm.apiKey")}\"")
        buildConfigField("String", "FCM_SENDER_ID", "\"${prop("mailsail.fcm.senderId")}\"")
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    signingConfigs {
        if (uploadKey != null) {
            create("upload") {
                storeFile = file(uploadKey.getValue("storeFile"))
                storePassword = uploadKey["storePassword"]
                keyAlias = uploadKey["keyAlias"]
                keyPassword = uploadKey["keyPassword"]
            }
        }
    }

    buildTypes {
        release {
            signingConfig = signingConfigs.findByName("upload")
            isMinifyEnabled = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    testOptions {
        unitTests.isReturnDefaultValues = true
    }

    packaging {
        resources.excludes += setOf("META-INF/LICENSE*", "META-INF/NOTICE*")
    }
}

ksp {
    arg("room.schemaLocation", "$projectDir/schemas")
}

dependencies {
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.process)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.navigation.compose)
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.ui.tooling.preview)
    implementation(libs.compose.material3)
    implementation(libs.compose.material.icons)
    debugImplementation(libs.compose.ui.tooling)
    debugImplementation(libs.compose.ui.test.manifest)

    implementation(libs.room.runtime)
    implementation(libs.room.ktx)
    ksp(libs.room.compiler)
    implementation(libs.sqlcipher)
    implementation(libs.androidx.sqlite)

    implementation(libs.tink)
    implementation(platform(libs.firebase.bom))
    implementation(libs.firebase.messaging)
    implementation(libs.okhttp)
    implementation(libs.kotlinx.serialization.json)
    implementation(libs.kotlinx.coroutines.android)
    implementation(libs.androidx.biometric)
    implementation(libs.androidx.fragment)
    implementation(libs.camerax.camera2)
    implementation(libs.camerax.lifecycle)
    implementation(libs.camerax.view)
    implementation(libs.zxing.core)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    testImplementation(libs.okhttp.mockwebserver)

    androidTestImplementation(libs.androidx.test.core)
    androidTestImplementation(libs.androidx.test.runner)
    androidTestImplementation(libs.androidx.test.junit)
    androidTestImplementation(libs.androidx.uiautomator)
    androidTestImplementation(libs.kotlinx.coroutines.test)
    androidTestImplementation(platform(libs.compose.bom))
    androidTestImplementation(libs.compose.ui.test.junit4)
}
