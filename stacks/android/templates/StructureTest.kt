// From agent-buenzli, stacks/android/templates/StructureTest.kt. The source sets and the tables BANS and SHAPES are the
// project's own; a newer version of the template replaces the part below them.
package com.example.app

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Test

/** The folders below `src` that hold the app's code. Add your flavours and build types: `{main,*Main,demo,debug}`. */
internal const val MAIN = "{main,*Main}"

/** The folders below `src` that hold tests and what only tests use. */
internal const val TESTS = "{test*,*Test*}"

/** Folders below `src` that no row reads, each with its reason. */
internal val LEFT_OUT = listOf<String>()

/** Which files do not name what. Take the rows that fit, with the folders and packages of the project. */
internal val BANS = listOf(
    // ANDARCH-01: the data layer knows nothing of the UI.
    Ban("LayersPointDown", inside = listOf("app/src/$MAIN/**/data/**.kt"), packages = listOf("com.example.app.ui")),
    // ANDARCH-03: the UI takes its data from repositories.
    Ban(
        "NoDataSourceInUi",
        inside = listOf("app/src/$MAIN/**/ui/**.kt"),
        packages = listOf("com.example.app.data.db"),
        names = listOf("androidx.room", "androidx.room3", "androidx.datastore", "okhttp3", "io.ktor.client"),
    ),
    // ANDARCH-10: a pure module stays free of Android. Name only modules such as model and domain: one that holds Room
    // in `commonMain` is not pure.
    Ban(
        "NoAndroidInPureModules",
        inside = listOf("model/src/**.kt"),
        names = listOf("android", "androidx"),
        but = listOf("androidx.annotation"),
    ),
    // KT-15: domain time comes from an injected clock.
    Ban(
        "NoClockSystemOutsideContainer",
        inside = listOf("app/src/$MAIN/**/data/**.kt", "model/src/**.kt"),
        names = listOf(
            "kotlin.time.Clock.System",
            "kotlinx.datetime.Clock.System",
            "java.lang.System.currentTimeMillis",
            "java.time.Instant.now()",
        ),
    ),
    // ANDDATA-18: no release build throws the user's data away.
    Ban(
        "NoDestructiveMigrationInMain",
        inside = listOf("**/src/$MAIN/**.kt"),
        names = listOf("", "From", "OnDowngrade").map { "*.fallbackToDestructiveMigration$it" },
    ),
    // ANDSEC-17: one wrapper logs. The calls, since a level such as Log.ERROR is no log line.
    Ban(
        "NoDirectAndroidLog",
        inside = listOf("**/src/$MAIN/**.kt"),
        names = listOf("v", "d", "i", "w", "e", "wtf", "println").map { "android.util.Log.$it" },
        owners = listOf("app/src/main/kotlin/com/example/app/AppLog.kt"),
    ),
    // ANDSEC-21: the library is deprecated.
    Ban("NoSecurityCrypto", inside = listOf("**/src/**.kt"), names = listOf("androidx.security.crypto")),
    // KTTEST-05: a test waits for a condition, not for a time.
    Ban(
        "NoSleepInTests",
        inside = listOf("**/src/$TESTS/**.kt"),
        names = listOf("java.lang.Thread.sleep", "android.os.SystemClock.sleep"),
    ),
    // ANDUI-08: a ViewModel outlives the activity. The Context has its row in SHAPES.
    Ban(
        "ViewModelNoAndroidTypes",
        inside = listOf("**/src/$MAIN/**ViewModel.kt"),
        names = listOf(
            "android.app.Activity",
            "android.app.Application",
            "android.content.res.Resources",
            "androidx.lifecycle.AndroidViewModel",
            "androidx.lifecycle.Lifecycle",
            "androidx.lifecycle.LifecycleOwner",
        ),
    ),
    // ANDUI-02: a stream stops when nobody looks.
    Ban(
        "StateInWhileSubscribed",
        inside = listOf("**/src/$MAIN/**ViewModel.kt"),
        names = listOf("Eagerly", "Lazily").map { "kotlinx.coroutines.flow.SharingStarted.$it" },
    ),
    // ANDUI-47: motion comes from the theme. The folder of the design system stays out of `inside`.
    Ban(
        "NoRawAnimationSpecInUi",
        inside = listOf("app/src/$MAIN/**/ui/**.kt"),
        names = listOf("androidx.compose.animation.core.tween", "androidx.compose.animation.core.spring"),
    ),
    // AND-04: the user's locale formats what the user reads.
    Ban(
        "NoFixedLocaleInUi",
        inside = listOf("app/src/$MAIN/**/ui/**.kt"),
        names = listOf("US", "UK", "ENGLISH", "GERMANY", "GERMAN", "FRANCE", "FRENCH").map { "java.util.Locale.$it" },
    ),
    // ANDDATA-12: no reflection in serialization.
    Ban(
        "BannedReflectionSerializers",
        inside = listOf("**/src/**.kt"),
        names = listOf("com.google.gson", "com.squareup.moshi.kotlin.reflect", "retrofit2.converter.gson"),
    ),
    // KTTEST-17, a KMP module: Ban("CommonTestNoJUnit", listOf("**/src/commonTest/**.kt"), listOf("org.junit"))
    // ANDARCH-15, if the project keeps its libraries free of DI:
    // Ban("NoDiFrameworkInLibraries", listOf("core/**/src/**.kt"), listOf("dagger", "javax.inject", "org.koin"))
)

/** Places that no name describes. Take the rows that fit here too. */
internal val SHAPES = listOf(
    // ANDUI-08: a Context that is held; the parameter of one call is not.
    Shape(
        "ViewModelNoAndroidTypes",
        inside = listOf("**/src/$MAIN/**ViewModel.kt"),
        finds = Regex("""\bva[lr]\s+\w+\s*:\s*(?:[\w.]+\.)?Context\b"""),
    ),
    // ANDUI-28: a list of data has keys, by name or as the second argument. A fixed number of items needs none.
    Shape(
        "LazyItemsHaveKey",
        inside = listOf("**/src/$MAIN/**.kt"),
        finds = Regex("""(?<![\w.])(?<!fun )(?<!fun <[^>\n]{1,60}> )items(?:Indexed)?\s*\("""),
        unless = Regex(
            """\bkey\s*=\s*+(?!null\b)|^\w+\s*\([^,]*,\s*+(?!\w+\s*=(?!=)|null\b)[\w:({]|""" +
                """\(\s*(?:count\s*=\s*)?(?:\d|(?:count|\w*Count|\w*COUNT)\b(?!\s*[.=?]))""",
        ),
    ),
    // ANDUI-59: back belongs to the navigation library while a screen has nothing to close. `enabled` is the first
    // argument of BackHandler; that of NavigationBackHandler is the state.
    Shape(
        "BackHandlerHasEnabledArg",
        inside = listOf("**/src/$MAIN/**.kt"),
        finds = Regex("""(?<![\w.])(?<!fun )(?:BackHandler\s*[({]|NavigationBackHandler\s*\()"""),
        unless = Regex(
            """\b(?:enabled|isBackEnabled)\s*=\s*+(?!true\s*(?:,|$))|""" +
                """^BackHandler\s*\(\s*+(?!\w+\s*=(?!=)|true\s*(?:,|$))[\w!(]|""" +
                """^NavigationBackHandler\s*\([^,]*,\s*+(?!\w+\s*=(?!=)|true\s*(?:,|$))[\w!(]""",
        ),
    ),
    // ANDUI-40: colours live in the theme.
    Shape(
        "NoRawColorOutsideTheme",
        inside = listOf("**/src/$MAIN/**.kt"),
        finds = Regex("""(?<![\w.])Color\(\s*(?:\w+\s*=\s*)?0x\w+"""),
        owners = listOf("app/src/main/kotlin/com/example/app/ui/theme/Color.kt"),
    ),
    // KTCORO-05: the mutable flow is private. The indent tells a member from what is local to it, so the body of a
    // function outside a class looks like a member; a project that indents by two spaces writes {0,2}.
    Shape(
        "NoPublicMutableFlow",
        inside = listOf("**/src/$MAIN/**{ViewModel,Repository}.kt"),
        finds = Regex(
            """(?m)^(?: {0,4}|\t)(?:@[\w.:]+(?:\([^()\n]*\))?[ \t]+)*+""" +
                """(?:(?:public|protected|internal|override|open|final)\s+)*+va[lr]\s+\w+\s*""" +
                """(?:[:=]|by\s+lazy\s*\{)\s*Mutable(?:State|Shared)Flow\b""",
        ),
    ),
    // ANDUI-04: a result is state that the UI consumes. A private stream into the ViewModel is none; only its name
    // tells it (`refreshRequests`, `userIntents`), and `_refresh` is the name of one that the UI sees.
    Shape(
        "NoEventStreamInViewModel",
        inside = listOf("**/src/$MAIN/**ViewModel.kt"),
        finds = Regex(
            """(?:\bprivate\s+)?\bva[lr]\s+\w++\s*+(?::\s*+[^=\n]+)?\s*+(?:field\b\s*+(?::[^=\n]+)?\s*+)?""" +
                """(?:=|\bby\s+lazy\s*(?:\([^()\n]*\)\s*)?\{)\s*""" +
                """(?:[\w.]+\.)?(?:MutableSharedFlow|Channel)\s*(?:<[^={};]{1,200}?>)?\s*\(""",
        ),
        unless = Regex(
            """^private\s+va[lr]\s+(?!_)(?!\w*(?i:event|effect|fail|error|navigat|feedback|result|finish|message))""" +
                """(?:(?:refresh|reload|retry|load|input|action|intent|query|trigger)|""" +
                """\w*(?:Refresh|Reload|Retry|Load|Input|Action|Intent|Query|Trigger))s?(?![a-z])""",
        ),
    ),
    // ANDUI-63: a key that is not serializable breaks when the back stack is saved. Keys below a type of your own:
    // put its name beside NavKey.
    Shape(
        "NavKeysSerializable",
        inside = listOf("**/src/$MAIN/**.kt"),
        finds = Regex(
            """(?m)^(?:[ \t]*+@[\w.]+(?:\((?:[^()]++|\((?:[^()]++|\([^()]*+\))*+\))*+\))?\s+)*+[ \t]*+""" +
                """((?:(?:data|internal|private|public|open|final)\s+)*+(?:class|object)\s+\w+(?:\s*<[^>\n]*>)?""" +
                """(?:\s+(?:(?:private|protected|internal)\s+)?constructor\b)?""" +
                """(?:\s*\((?:[^()]++|\([^()]*+\))*+\))?\s*:\s*+""" +
                """(?:[^{\n]*,[ \t]*\r?\n)*[^{\n]*(?<![<\w])NavKey\b(?!\s*>))""",
        ),
        unless = Regex("""@(?:[\w.]+\.)?Serializable\b"""),
    ),
    // KTTEST-12: names that every device accepts.
    Shape("NoBacktickTestNames", inside = listOf("**/src/$TESTS/**.kt"), finds = Regex("""\bfun\s+`""")),
    // KT-11: no exemption without a reason.
    Shape(
        "SuppressionHasReason",
        inside = listOf("**/src/**.kt"),
        finds = Regex(
            """(?m)^(?:[ \t]*//[ \t]*reason:.*\r?\n)?[^\n/"*@]*""" +
                """(?:@[\w.]+[ \t]+)*@(?:\w+:)?Suppress\([^)]*\).*""",
        ),
        unless = Regex("""//[ \t]*reason:[ \t]*\S"""),
        text = Text.ALL,
    ),
    // GRADLE-11: keep rules name what they keep. The rules of a benchmark build stay out of `inside`.
    Shape(
        "NarrowKeepRules",
        inside = listOf("app/proguard-rules.pro"),
        finds = Regex(
            """(?m)^[ \t]*(?:-dont(?:optimize|obfuscate)\b|-keep\S*\s+(?:(?:public|final|abstract)\s+)*""" +
                """(?:class|interface|enum)\s+(?:[\w.$*]+\s*,\s*)*(?:[\w.]+\.)?\*\*?(?:\s*,\s*[\w.$*]+)*""" +
                """\s*\{(?:(?:[^{}]*;)?\s*(?:(?:public|protected)\s+)*\*;|""" +
                """(?=[^{}]*<fields>;)[^{}]*<methods>;)[^{}]*\})""",
        ),
    ),
    // ANDSEC-01: a new permission is a decision; the reviewed ones stand here.
    Shape(
        "ManifestPermissionAllowList",
        inside = listOf("**/src/$MAIN/AndroidManifest.xml"),
        finds = Regex("""<uses-permission\b"""),
        unless = Regex(
            """["']android\.permission\.(?:INTERNET|POST_NOTIFICATIONS)["']|""" +
                """\btools:node\s*=\s*["']remove(?:All)?["']""",
        ),
    ),
)

class StructureTest {
    private val root = generateSequence(File("").absoluteFile) { it.parentFile }
        .first { File(it, "settings.gradle.kts").exists() || File(it, "settings.gradle").exists() }

    @Test
    fun files_name_nothing_that_is_banned_there() {
        assertEquals("", problems(root, BANS, SHAPES).joinToString("\n"))
    }

    @Test
    fun every_source_set_is_main_or_test() {
        assertEquals("", unreadSourceSets(root, listOf(MAIN, TESTS) + LEFT_OUT).joinToString("\n"))
    }
}

/**
 * One row of the table: names that some files do not use.
 *
 * @property id the check id of the rule; `@Suppress("<id>") // reason: <why>` on its own line frees the statement or
 *   declaration below it, `@file:Suppress` the file.
 * @property inside the files, as globs from the project's root (`**` and a slash stand for any number of folders);
 *   each has to match a file.
 * @property names packages, classes or calls of others by their full name, each with all that is below it
 *   (`java.lang.Thread.sleep`). With `()` at the end only the call without an argument, with `*.` in front a call on
 *   any receiver.
 * @property packages the same for packages of the project; each has to exist.
 * @property but names that are allowed although [names] or [packages] covers them.
 * @property owners the files that may; one that has no need of it any more is reported.
 */
internal class Ban(
    override val id: String,
    override val inside: List<String>,
    val names: List<String> = emptyList(),
    val packages: List<String> = emptyList(),
    val but: List<String> = emptyList(),
    override val owners: List<String> = emptyList(),
) : Row {
    /** Whether the full [name] is banned; [bare] says that it is called without an argument. */
    fun covers(name: String, bare: Boolean = false) =
        coversExactly(name, bare) || ".Companion." in name && coversExactly(name.replace(".Companion.", "."), bare)

    private fun coversExactly(name: String, bare: Boolean) = but.none { name.isIn(it) } &&
        (names + packages).any { name.isIn(it) || bare && "$name()" == it || coversMember(it, name) }

    /** Whether [name], said of a receiver that the reader does not know, is banned. */
    fun coversMember(name: String) = names.any { coversMember(it, name) }

    private fun coversMember(ban: String, name: String) = ban.startsWith("*.") && ban.drop(2) in name.split('.')
}

private fun String.isIn(top: String) = startsWith("$top.") || this == top && '.' in top

/** What a [Shape] is searched in: code without comments and strings, with its strings, or all of the file. */
internal enum class Text { CODE, STRINGS, ALL }

/**
 * A row for a place that no name describes: a call without an argument, a declaration, a line of a manifest or of
 * keep rules. The files are Kotlin, `.xml`, `.pro`, `.cfg` and `.keep`; [id], [inside] and [owners] are those of a
 * [Ban].
 *
 * @property finds what is a hit. A match that ends with `(` takes the arguments of the call with it, one that begins
 *   with `<` the whole tag. The first group, where there is one, is the place: for a declaration that is matched with
 *   its annotations.
 * @property unless what makes it none, searched in the match and what it took; an argument of an inner call does not
 *   count.
 * @property text where [finds] is searched; the strings of XML and keep rules always count.
 */
internal class Shape(
    override val id: String,
    override val inside: List<String>,
    val finds: Regex,
    val unless: Regex? = null,
    val text: Text = Text.CODE,
    override val owners: List<String> = emptyList(),
) : Row

internal sealed interface Row {
    val id: String
    val inside: List<String>
    val owners: List<String>
}

/** Every place that breaks a row, every glob, package and owner that no longer fits the project, and every name that cannot be read. */
internal fun problems(root: File, bans: List<Ban>, shapes: List<Shape> = emptyList()): List<String> {
    val files = root.sources()
        .associate { it.pathIn(root) to lazy { READERS.getValue(it.extension)(it.readText().removePrefix("\uFEFF")) } }
        .toSortedMap()
    val packages by lazy { files.values.mapNotNull { (it.value as? KotlinFile)?.itsPackage }.toSet() }
    return root.undecodable() + (bans + shapes).flatMap { row ->
        val matches = row.inside.associateWith { glob -> glob.asGlob().let { files.keys.filter(it::matches) } }
        val hits = matches.values.flatten().distinct().sorted().associateWith { files.getValue(it).value.hits(row) }
        matches.filterValues { it.isEmpty() }.keys
            .map { "${row.id}: no file matches $it, so nothing was checked there" } +
            (row as? Ban)?.packages.orEmpty().filter { own -> packages.none { it == own || it.isIn(own) } }
                .map { "${row.id}: no file declares the package $it, so nothing looks for it" } +
            row.owners.filter { hits[it].isNullOrEmpty() }
                .map { "${row.id}: the owner $it does not need the ban lifted, take it out of the list" } +
            (hits - row.owners.toSet()).flatMap { (path, found) ->
                found.map { (line, name) -> "$path:$line: ${row.id}: $name" }
            }
    }
}

/** The folders `src/<name>` with Kotlin files or a manifest whose name none of [sets] covers, so that rows can miss them. */
internal fun unreadSourceSets(root: File, sets: List<String>): List<String> {
    val known = sets.map { it.asGlob() }
    return root.sources().filter { it.extension == "kt" || it.name == "AndroidManifest.xml" }
        .mapNotNull { file ->
            val folders = file.pathIn(root).split('/').dropLast(1)
            // the modules, or a package, can lie below a folder `src` of their own
            val sets = folders.indices.filter { folders[it] == "src" && it + 1 < folders.size }.map { folders.take(it + 2) }
            sets.lastOrNull()?.takeIf { sets.none { path -> known.any { it.matches(path.last()) } } }
        }
        .distinct()
        .map { set -> set.joinToString("/") +
            ": neither MAIN nor TESTS covers it. Add it there or, with a reason, to LEFT_OUT" }
        .sorted().toList()
}

/** The files that a row can read. */
private fun File.sources() = walk()
    .filter { it.isFile && it.extension in READERS }

/** Without hidden folders and build output. */
private fun File.walk() = walkTopDown()
    .onEnter { it == this || !it.name.startsWith(".") && !it.isBuildOutput(this) }

/** Files and folders whose name is not in the encoding of this JVM: it cannot open them, and the walk goes past them. */
private fun File.undecodable() = walk().filter { '\uFFFD' in it.name && !it.exists() }.map {
    "${it.pathIn(this)}: this JVM cannot read the name, so nothing was checked there. Run the test with LC_ALL=C.UTF-8"
}.toList()

private fun File.pathIn(root: File) = relativeTo(root).invariantSeparatorsPath

/** A folder `build` that is no package of the sources. */
private fun File.isBuildOutput(root: File) = name == "build" && "src" !in pathIn(root).split('/')

private fun String.asGlob() = Regex("""\*\*/|\*\*|[*{},]|[^*{},]+""").replace(this) {
    when (it.value) {
        "**/" -> "(?:.*/)?"
        "**" -> ".*"
        "*" -> "[^/]*"
        "{" -> "(?:"
        "," -> "|"
        "}" -> ")"
        else -> Regex.escape(it.value)
    }
}.toRegex()

private const val PART = """(?:\w+|`[^`\n]+`)"""
private val PACKAGE = Regex("""(?m)^[ \t]*package\s+($PART(?:\.$PART)*)""")
private val IMPORT = Regex("""(?m)^[ \t]*import\s+($PART(?:\.$PART)*(?:\.\*)?)(?:\s+as\s+($PART))?""")
private const val RECEIVER = """(?:(?<!\.)\.|::)\s*"""
private val NAME = Regex("""($RECEIVER)?(\b[A-Za-z_]\w*|`[^`\n]+`)((?:\s*(?:\??\.|::)\s*$PART)*)(\s*\(\s*\))?""")
private const val REASON = """[ \t]*//[ \t]*reason:[ \t]*\S.*"""
private val SUPPRESS = Regex("""(?m)^($REASON\r?\n)?[ \t]*@(file:)?Suppress\(([^)]*)\)($REASON)?[ \t]*$""")
private val ANNOTATION = Regex("""\s*@[\w:.]+""")

/** What Kotlin imports by itself, as far as a ban may want it. */
private val DEFAULT_IMPORTS = listOf("java.lang", "kotlin", "kotlin.io")

/** The end of a line, or the start of the next one, that shows that a statement goes on. */
private val GOES_ON = Regex("""(?:[=,*/%<(&|:.]|->|\?:|(?<!\+)\+|(?<!-)-|\b(?:else|by|in|is|as))$""")
private val WENT_ON = Regex("""\.|\?\.|\?:|&&|\|\||[={:]|(?:else|as|by|catch|finally|where)\b""")
private val ACCESSOR = Regex("""[gs]et\s*\(|field\s*=""")
private val CONSTRUCTOR =
    Regex("""(?:@[\w.]+(?:\([^)]*\))?\s+)*(?:(?:public|protected|internal|private)\s+)?constructor\b""")
private val CONDITION = Regex("""\s*(?:if|for|while)\s*\(""")
private val REFERENCE = Regex("""::\s*\w+$""")
private val PROPERTY = Regex("""\s*(?:\w+\s+)*va[lr]\b""")
private val TYPE = Regex("""\s*(?:\w+\s+)*(?:class|interface|object)\b""")
private val DO = Regex("""\s*do\b""")

/** A name in the code: where, its first part, all of it, whether a receiver stands before it, and `()` behind it. */
private class Use(val at: Int, val head: String, val name: String, val ofReceiver: Boolean, val bare: Boolean)

private val READERS: Map<String, (String) -> SourceFile> =
    mapOf("kt" to ::KotlinFile, "xml" to ::XmlFile) + listOf("pro", "cfg", "keep").associateWith { ::KeepRules }

/** The text of a file; [code] and [strings] are as long as [source], with blanks for what does not count. */
private abstract class SourceFile(val source: String, val code: String, val strings: String = code) {
    /** The check ids that are suppressed, each list with the part of the file it covers. */
    abstract val suppressions: List<Pair<List<String>, IntRange>>

    /** The line and the text of each place that breaks [row] and is not suppressed. */
    fun hits(row: Row): List<Pair<Int, String>> = when (row) {
        is Ban -> names(row)
        is Shape -> shapes(row)
    }.filter { (at, _) -> suppressions.none { (ids, where) -> row.id in ids && at in where } }
        .map { (at, name) -> lineOf(at) to name }

    private val lineStarts by lazy { listOf(0) + code.indices.filter { code[it] == '\n' }.map { it + 1 } }

    private fun lineOf(at: Int) = lineStarts.binarySearch(at).let { if (it < 0) -it - 1 else it + 1 }

    /** Where a name that [ban] covers stands; only Kotlin has names. */
    open fun names(ban: Ban): List<Pair<Int, String>> = emptyList()

    private fun shapes(shape: Shape): List<Pair<Int, String>> {
        val text = when (shape.text) {
            Text.CODE -> code
            Text.STRINGS -> strings
            Text.ALL -> source
        }
        return shape.finds.findAll(text)
            .filterNot { shape.unless?.containsMatchIn(it.value + text.takenBy(it)) ?: false }
            .map { match ->
                val place = match.groups.drop(1).firstOrNull() ?: match.groups[0]!!
                val blanks = place.value.takeWhile { it.isWhitespace() }.length
                place.range.first + blanks to place.value.trim().lineSequence().first()
            }
            .toList()
    }

    /** What belongs to [match] and stands behind it. */
    private fun String.takenBy(match: MatchResult): String {
        val from = match.range.last + 1
        return when {
            match.value.endsWith("(") && code[from - 1] == '(' -> outermost(from, closing(from - 1))
            match.value.trimStart().startsWith("<") -> substring(from, tagEnd(match.range.first).coerceAtLeast(from))
            else -> ""
        }
    }

    /** The text between two brackets without what stands in brackets of its own. */
    private fun String.outermost(from: Int, to: Int): String {
        var depth = 0
        return substring(from, to).filterIndexed { i, _ ->
            val closes = code[from + i] in ")]}"
            if (closes) depth--
            (depth == 0).also { if (code[from + i] in "([{") depth++ }
        }
    }

    private fun tagEnd(from: Int): Int {
        var quote: Char? = null
        for (at in from until code.length) {
            when {
                quote != null -> if (code[at] == quote) quote = null
                code[at] in "\"'" -> quote = code[at]
                code[at] == '>' -> return at
            }
        }
        return code.length
    }

    protected fun closing(open: Int): Int {
        var depth = 0
        for (at in open until code.length) {
            if (code[at] in "([{") depth++
            if (code[at] in ")]}" && --depth == 0) return at
        }
        return code.length
    }

    protected fun String.ids() = split(',').map { it.trim().trim('"') }
}

/** A manifest or a resource: `tools:ignore` frees its own tag when a comment with the reason stands above the tag. */
private class XmlFile(text: String) : SourceFile(text, XML_COMMENT.blank(text)) {
    override val suppressions = TAG.findAll(code).mapNotNull { tag ->
        val ids = IGNORE.find(tag.value)?.groupValues?.get(1) ?: return@mapNotNull null
        val above = source.substring(0, tag.range.first).trimEnd()
        (ids.ids() to tag.range).takeIf { XML_REASON.containsMatchIn(above) }
    }.toList()
}

/** Keep rules of the shrinker: `#suppress` below its reason frees the rule behind it. */
private class KeepRules(text: String) : SourceFile(text, KEEP_COMMENT.blank(text)) {
    override val suppressions = KEEP_SUPPRESS.findAll(source).map { match ->
        val directiveEnd = match.range.last + 1
        val from = (directiveEnd until code.length).firstOrNull { !code[it].isWhitespace() } ?: code.length
        val lineEnd = code.indexOf('\n', from).takeIf { it > 0 } ?: code.length
        val brace = code.indexOf('{', from).takeIf { it in from until lineEnd }
        match.groupValues[1].ids() to from..(brace?.let(::closing) ?: lineEnd)
    }.toList()
}

private val XML_COMMENT = Regex("""<!--[\s\S]*?(?:-->|$)""")
private val XML_REASON = Regex("""<!--\s*reason:\s*[^\s-](?:[^-]++|-(?!->))*+-->$""")
private val TAG = Regex("""<[\w.:-]+(?:\s+[\w.:-]+\s*=\s*(?:"[^"]*"|'[^']*'))*\s*/?>""")
private val IGNORE = Regex("""\btools:ignore\s*=\s*["']([^"']*)["']""")
private val KEEP_COMMENT = Regex("""#.*""")
private val KEEP_SUPPRESS =
    Regex("""(?m)^[ \t]*#[ \t]*reason:[ \t]*\S.*\r?\n[ \t]*#suppress[ \t]+([\w, ]+?)[ \t]*\r?$""")

/** This text with blanks for each match. */
private fun Regex.blank(text: String) = replace(text) { it.value.replace(Regex("""\S"""), " ") }

/** One file: the names in its code, what its imports make of them, and where a check is suppressed. */
private class KotlinFile(text: String) :
    SourceFile(text, CodeOnly(text).read(), CodeOnly(text, keepStrings = true).read()) {
    private val imports = IMPORT.findAll(code).toList()
    private val named = imports.filterNot { it.full.endsWith("*") }
        .associate { it.groupValues[2].plain().ifEmpty { it.full.substringAfterLast('.') } to it.full }
    private val stars =
        DEFAULT_IMPORTS + imports.map { it.full }.filter { it.endsWith("*") }.map { it.removeSuffix(".*") }
    override val suppressions = SUPPRESS.findAll(source).mapNotNull { match ->
        val (above, file, ids, beside) = match.destructured
        val end = match.range.last + 1
        val isCode = code[match.value.indexOf('@', above.length) + match.range.first] == '@'
        val where = if (file.isEmpty()) end..elementEnd(end) else code.indices
        (ids.ids() to where).takeIf { isCode && (above + beside).isNotEmpty() }
    }.toList()

    private val uses = NAME.findAll(IMPORT.replace(code) { it.value.replace(Regex("\\S"), " ") }).map { match ->
        val (receiver, head, rest, brackets) = match.destructured
        val bare = brackets.isNotEmpty() || rest.contains(REFERENCE)
        Use(match.groups[2]!!.range.first, head.plain(), (head + rest).plain(), receiver.isNotEmpty(), bare)
    }.toList()

    val itsPackage = PACKAGE.find(code)?.full

    override fun names(ban: Ban): List<Pair<Int, String>> {
        val inImports = imports.filter { ban.covers(it.full) }.map { it.groups[1]!!.range.first to it.full }
        val open = stars.filterNot { ban.covers("$it.*") }
        val inCode = uses.mapNotNull { use ->
            val import = named[use.head]
            when {
                use.ofReceiver -> use.name.takeIf { ban.coversMember(it) }
                import == null -> use.name.takeIf { ban.covers(it, use.bare) }
                    ?: open.map { "$it.${use.name}" }.firstOrNull { ban.covers(it, use.bare) }
                ban.covers(import) -> null // the import is the hit
                else -> (import + use.name.removePrefix(use.head)).takeIf { ban.covers(it, use.bare) }
            }?.let { use.at to it }
        }
        return inImports + inCode
    }

    private val MatchResult.full get() = groupValues[1].plain()

    private fun String.plain() = filterNot { it.isWhitespace() || it in "`?" }.replace("::", ".")

    /** Where the statement or declaration ends that begins after [start]; too early rather than too late. */
    private fun elementEnd(start: Int): Int {
        var at = start
        while (true) {
            val annotation = ANNOTATION.matchAt(code, at) ?: break
            at = annotation.range.last + 1
            if (code.startsWith("(", at)) at = closing(at) + 1
        }
        val from = at
        var typeArguments = 0
        while (at < code.length) {
            when (code[at]) {
                '(', '[', '{' -> at = closing(at)
                ')', ']', '}', ';' -> return at
                '<' -> if (code[at - 1].isLetterOrDigit()) typeArguments++
                '>' -> if (code[at - 1] != '-' && typeArguments > 0) typeArguments--
                ',' -> if (typeArguments == 0 && !TYPE.matchesAt(code, from)) return at
                '\n' -> if (!goesOn(from, at)) return at
            }
            at++
        }
        return code.length
    }

    /** Whether the element that begins at [from] goes on after the line end [at]. */
    private fun goesOn(from: Int, at: Int): Boolean {
        val next = (at until code.length).firstOrNull { !code[it].isWhitespace() } ?: return false
        val before = code.substring(from, at).trimEnd()
        return before.isBlank() || GOES_ON.containsMatchIn(before.takeLast(9)) || WENT_ON.matchesAt(code, next) ||
            ACCESSOR.matchesAt(code, next) && PROPERTY.matchesAt(code, from) ||
            CONSTRUCTOR.matchesAt(code, next) && TYPE.matchesAt(code, from) ||
            CONDITION.matchAt(code, from)?.let { closing(it.range.last) == from + before.length - 1 } ?: false ||
            code.startsWith("while", next) && DO.matchesAt(code, from)
    }
}

/** Blanks comments and the text of strings; code in a string template stays, and so does every line end. */
private class CodeOnly(private val source: String, private val keepStrings: Boolean = false) {
    private val out = source.toCharArray()
    private var at = 0

    fun read(): String {
        code(inTemplate = false)
        return String(out)
    }

    private fun code(inTemplate: Boolean) {
        var open = 0
        while (at < source.length) {
            val dollars = dollars()
            when {
                next("//") -> while (at < source.length && source[at] != '\n') blank(1)
                next("/*") -> comment()
                source.startsWith("\"", at + dollars) -> {
                    text(dollars)
                    string(if (next("\"\"\"")) "\"\"\"" else "\"", dollars.coerceAtLeast(1))
                }
                next("'") -> character()
                next("`") -> at = (source.indexOf('`', at + 1) + 1).takeIf { it > 0 } ?: source.length
                inTemplate && next("}") && open == 0 -> return
                else -> {
                    if (next("{")) open++ else if (next("}")) open--
                    at++
                }
            }
        }
    }

    private fun comment() {
        blank(2)
        while (at < source.length && !next("*/")) if (next("/*")) comment() else blank(1)
        blank(2)
    }

    private fun character() {
        at++
        text(if (next("\\")) 2 else 1)
        while (at < source.length && !next("'") && !next("\n")) text(1)
        at++
    }

    /** [dollars] is how many of them open a template in this string. */
    private fun string(quote: String, dollars: Int) {
        val raw = quote.length == 3
        at += quote.length
        while (at < source.length && !next(quote)) {
            val here = dollars()
            when {
                here >= dollars && source.startsWith("{", at + here) -> {
                    text(here + 1)
                    code(inTemplate = true)
                    text(1)
                }
                here > 0 -> text(here)
                !raw && next("\n") -> return
                else -> text(if (!raw && next("\\")) 2 else 1)
            }
        }
        at += quote.length
        while (raw && next("\"")) at++
    }

    private fun dollars(): Int {
        var end = at
        while (end < source.length && source[end] == '$') end++
        return end - at
    }

    private fun next(text: String) = source.startsWith(text, at)

    private fun text(count: Int) {
        if (keepStrings) at = minOf(at + count, source.length) else blank(count)
    }

    private fun blank(count: Int) = repeat(count) {
        if (at < source.length) {
            if (source[at] != '\n') out[at] = ' '
            at++
        }
    }
}
