# Keep kotlinx.serialization generated serializers if minification is enabled later.
-if @kotlinx.serialization.Serializable class **
-keep,allowobfuscation class <1>$$serializer { *; }
-keepclassmembers class <1> {
    *** Companion;
}
-keepclasseswithmembers class <1> {
    kotlinx.serialization.KSerializer serializer(...);
}

# OkHttp is covered by its consumer rules.
