# kotlinx.serialization
-keepattributes *Annotation*, InnerClasses
-keepclassmembers @kotlinx.serialization.Serializable class ** { *** Companion; *; }
# SQLCipher's JNI
-keep class net.zetetic.database.** { *; }
# Tink
-dontwarn com.google.errorprone.annotations.**
-dontwarn javax.annotation.**
