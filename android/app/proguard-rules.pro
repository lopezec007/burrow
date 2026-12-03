# kotlinx.serialization: keep the generated serializers of our own classes.
-keepattributes *Annotation*, InnerClasses
-dontnote kotlinx.serialization.AnnotationsKt
-keepclassmembers class kotlinx.serialization.json.** { *** Companion; }
-keepclasseswithmembers class kotlinx.serialization.json.** { kotlinx.serialization.KSerializer serializer(...); }
-keep,includedescriptorclasses class io.github.lopezec007.burrow.**$$serializer { *; }
-keepclassmembers class io.github.lopezec007.burrow.** { *** Companion; }
-keepclasseswithmembers class io.github.lopezec007.burrow.** { kotlinx.serialization.KSerializer serializer(...); }

