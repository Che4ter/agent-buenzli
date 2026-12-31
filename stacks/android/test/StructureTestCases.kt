// The cases of ../templates/StructureTest.kt, run by structure_test.sh. Fixtures are written for the test.
package com.example.app

import java.io.File
import kotlin.io.path.createTempDirectory
import org.junit.Assert.assertEquals
import org.junit.Test

class StructureTestCases {
    private val root = createTempDirectory("structure").toFile().apply { deleteOnExit() }
    private val inUi = "app/src/main/**/ui/**.kt"

    private fun file(path: String, text: String) = File(root, path).apply { parentFile.mkdirs() }.writeText(text)

    private fun ui(text: String) = file("app/src/main/kotlin/a/ui/Home.kt", text)

    private fun found(vararg names: String, but: List<String> = emptyList(), owners: List<String> = emptyList()) =
        problems(root, listOf(Ban("NoX", listOf(inUi), names.toList(), but = but, owners = owners)))

    private fun hit(line: Int, name: String) = listOf("app/src/main/kotlin/a/ui/Home.kt:$line: NoX: $name")

    @Test
    fun an_import_and_a_full_name_in_code_are_hits() {
        ui("package a.ui\n\nimport a.data.db.NoteDao\n\nval x = a.data.db.Other()\n")
        assertEquals(hit(3, "a.data.db.NoteDao") + hit(5, "a.data.db.Other"), found("a.data.db"))
    }

    @Test
    fun a_name_that_only_starts_alike_is_no_hit() {
        ui("import a.data.dbx.Y\nimport b.a.data.db.Z\nval s = My.a.data.db.X()\nval t = x().a.data.db\n")
        assertEquals(emptyList<String>(), found("a.data.db"))
    }

    @Test
    fun a_wildcard_import_of_the_package_is_a_hit() {
        ui("import a.data.db.*\n")
        assertEquals(hit(1, "a.data.db.*"), found("a.data.db"))
    }

    @Test
    fun a_name_after_a_star_is_found_on_any_receiver() {
        ui("val d = Room.builder()\n    .fallbackToDestructive()\n    .build()\nval e = b.fallbackToDestructive()\n")
        assertEquals(
            hit(2, "fallbackToDestructive") + hit(4, "b.fallbackToDestructive"),
            found("*.fallbackToDestructive"),
        )
    }

    @Test
    fun an_exception_lets_a_name_through() {
        ui("import androidx.paging.PagingSource\nimport androidx.pagingx.Y\n")
        assertEquals(hit(2, "androidx.pagingx.Y"), found("androidx", but = listOf("androidx.paging")))
    }

    @Test
    fun comments_and_strings_do_not_count_and_code_after_them_does() {
        ui(
            """
            // Thread.sleep(1)
            /* Thread.sleep(1) /* nested */ Thread.sleep(1) */
            val a = "Thread.sleep(1) \" Thread.sleep(1)"
            val b = QQQ Thread.sleep(1) "quoted" Thread.sleep(1)QQQQ
            val c = '"'; val d = '\''; val e = '\u0041'
            fun `it's fine "here`() = "${'$'}{map["k"]} Thread.sleep(1)"
            val f = "${'$'}{ if (x) { Thread.sleep(6) } else "" } Thread.sleep(1)"
            val g = ""; val h = Thread.sleep(7)
            """.trimIndent().replace("QQQ", "\"\"\"").replace("\"\"\"Q", "\"\"\"\""),
        )
        assertEquals(hit(7, "java.lang.Thread.sleep") + hit(8, "java.lang.Thread.sleep"), found("java.lang.Thread.sleep"))
    }

    @Test
    fun a_suppression_with_a_reason_frees_the_next_line_only() {
        ui(
            "@Suppress(\"NoX\") // reason: the driver has no callback\nThread.sleep(1)\nThread.sleep(1)\n" +
                "// reason: a long one\n@Suppress(\"Other\", \"NoX\")\nThread.sleep(1)\n",
        )
        assertEquals(hit(3, "java.lang.Thread.sleep"), found("java.lang.Thread.sleep"))
    }

    @Test
    fun a_suppression_without_a_reason_or_of_another_check_frees_nothing() {
        ui("@Suppress(\"NoX\")\nThread.sleep(1)\n@Suppress(\"NoXY\") // reason: y\nThread.sleep(1)\n@Suppress(\"NoX\") // reason:\nThread.sleep(1)\n")
        assertEquals(hit(2, "java.lang.Thread.sleep") + hit(4, "java.lang.Thread.sleep") + hit(6, "java.lang.Thread.sleep"), found("java.lang.Thread.sleep"))
    }

    @Test
    fun a_file_suppression_with_a_reason_frees_the_file() {
        ui("@file:Suppress(\"NoX\") // reason: the old store is read once\n\npackage a.ui\n\nimport a.data.db.X\n")
        assertEquals(emptyList<String>(), found("a.data.db"))
    }

    @Test
    fun an_owner_may_and_an_owner_that_no_longer_does_is_named() {
        ui("import a.data.db.X\n")
        file("app/src/main/kotlin/a/ui/Other.kt", "import a.data.X\n")
        val home = "app/src/main/kotlin/a/ui/Home.kt"
        assertEquals(emptyList<String>(), found("a.data.db", owners = listOf(home)))
        assertEquals(
            listOf("NoX: the owner app/src/main/kotlin/a/ui/Other.kt does not need the ban lifted, take it out of the list") +
                hit(1, "a.data.db.X"),
            found("a.data.db", owners = listOf("app/src/main/kotlin/a/ui/Other.kt")),
        )
    }

    @Test
    fun a_folder_without_a_kotlin_file_is_named() {
        file("app/src/main/kotlin/a/data/X.kt", "import a.data.db.X\n")
        assertEquals(listOf("NoX: no file matches $inUi, so nothing was checked there"), found("a.data.db"))
    }

    @Test
    fun two_stars_and_a_slash_stand_for_no_folder_too() {
        file("data/src/main/ui/X.kt", "import a.data.db.X\n")
        assertEquals(
            listOf("data/src/main/ui/X.kt:1: NoX: a.data.db.X"),
            problems(root, listOf(Ban("NoX", listOf("**/{data,domain}/src/main/**/ui/**.kt"), listOf("a.data.db")))),
        )
    }

    @Test
    fun build_and_hidden_folders_are_not_read() {
        ui("val x = 1\n")
        file("app/build/app/src/main/kotlin/a/ui/G.kt", "import a.data.db.X\n")
        file(".tools/app/src/main/kotlin/a/ui/G.kt", "import a.data.db.X\n")
        assertEquals(
            emptyList<String>(),
            problems(root, listOf(Ban("NoX", listOf("**/ui/**.kt"), listOf("a.data.db")))),
        )
    }

    @Test
    fun a_file_with_windows_line_ends_keeps_its_line_numbers() {
        ui("package a.ui\r\n\r\n@Suppress(\"NoX\") // reason: y\r\nimport a.data.db.X\r\nimport a.data.db.Y\r\n")
        assertEquals(hit(5, "a.data.db.Y"), found("a.data.db"))
    }

    @Test
    fun a_call_is_found_however_the_file_names_its_class() {
        val ban = "android.util.Log.d"
        for ((text, line) in listOf(
            "import android.util.Log\nval x = Log.d(1)\n" to 2,
            "import android.util.Log as ALog\nval x = ALog.d(1)\n" to 2,
            "import android.util.*\nval x = Log.d(1)\n" to 2,
            "val x = android.util.Log.d(1)\n" to 1,
            "val x = android.util.Log\n    .d(1)\n" to 1,
            "import android.util.Log\nval x = Log::d\n" to 2,
        )) {
            ui(text)
            assertEquals(text, hit(line, ban), found(ban))
        }
        ui("import android.util.Log.d\nval x = d(1)\n")
        assertEquals("an import that is a hit is not reported again at each use", hit(1, ban), found(ban))
        ui("import a.Log\nval x = Log.d(1)\nval y = logs().Log.d(1)\n")
        assertEquals("another class of that name", emptyList<String>(), found(ban))
    }

    @Test
    fun a_package_is_found_at_the_import_and_not_at_each_use() {
        ui("import a.data.db.NoteDao\nimport a.data.db.*\nval x = NoteDao()\nval y = Other()\n")
        assertEquals(hit(1, "a.data.db.NoteDao") + hit(2, "a.data.db.*"), found("a.data.db"))
    }

    @Test
    fun a_name_without_a_dot_is_the_start_of_a_package() {
        ui("package com.example.android.ui\nimport android.net.Uri\nval android = 1\n")
        assertEquals(hit(2, "android.net.Uri"), found("android"))
    }

    @Test
    fun brackets_after_a_name_ban_the_call_without_an_argument() {
        ui("import java.time.Instant\nval a = Instant.now(clock)\nval b = Instant.now()\nval c = f(Instant::now)\n")
        assertEquals(hit(3, "java.time.Instant.now") + hit(4, "java.time.Instant.now"), found("java.time.Instant.now()"))
    }

    @Test
    fun a_keyword_in_backticks_is_a_part_of_the_name() {
        ui("import a.`in`.db.X\n")
        assertEquals(hit(1, "a.in.db.X"), found("a.in.db"))
    }

    @Test
    fun a_suppression_covers_the_whole_statement_and_nothing_after_it() {
        val suppress = "@Suppress(\"NoX\") // reason: y\n"
        val chain = "val a = Room.builder(\n    1,\n)\n    .wipe()\n    .build()\n"
        val after = "val b = c.wipe()\n"
        for (element in listOf(
            chain,
            "@Other(\n    1,\n)\n$chain",
            "fun a() {\n    if (x) {\n        c.wipe()\n    } else {\n        d.wipe()\n    }\n}\n",
            "fun a() =\n    c.wipe()\n",
            "val a = f(\"x\") ?:\n    c.wipe()\n",
            "val n = \"=\"\n",
            "n++\n",
        )) {
            ui(suppress + element + after)
            assertEquals(element, hit(1 + element.count { it == '\n' } + 1, "c.wipe"), found("*.wipe"))
        }
        ui("fun a() {\n    ${suppress}    c.wipe()\n}\n\nfun b() = c.wipe()\n")
        assertEquals(hit(6, "c.wipe"), found("*.wipe"))
    }

    @Test
    fun a_file_suppression_counts_only_as_code() {
        val text = "@file:Suppress(\"NoX\") // reason: y\n"
        val use = "\nval x = c.wipe()\n"
        ui("\uFEFF$text$use")
        assertEquals("behind a byte order mark", emptyList<String>(), found("*.wipe"))
        ui("// reason: y\n" + "@file:Suppress(\n    \"Other\",\n    \"NoX\",\n)\n$use")
        assertEquals("over several lines", emptyList<String>(), found("*.wipe"))
        ui("/*\n$text*/$use")
        assertEquals("in a comment", 1, found("*.wipe").size)
        ui("val s = \"\"\"\n$text\"\"\"$use")
        assertEquals("in a string", 1, found("*.wipe").size)
    }

    @Test
    fun a_string_with_more_dollars_has_templates_with_as_many() {
        ui(
            """
            val a = QQQQ" { "k": "%{ c.wipe()" } QQ"
            val b = c.wipe()
            val d = QQ"%{c.wipe()} %%{e.wipe()}"
            """.trimIndent().replace("QQQQ\"", "%%\"\"\"").replace("} QQ\"", "} \"\"\"").replace("QQ\"", "%%\"").replace('%', '$'),
        )
        assertEquals(hit(2, "c.wipe") + hit(3, "e.wipe"), found("*.wipe"))
    }

    @Test
    fun a_package_of_the_project_that_is_gone_is_named() {
        ui("package a.ui\n")
        file("data/src/main/kotlin/a/data/db/X.kt", "package a.data.db.notes\n")
        val ban = Ban("NoX", listOf(inUi), packages = listOf("a.data.db", "a.data.store"))
        assertEquals(listOf("NoX: no file declares the package a.data.store, so nothing looks for it"), problems(root, listOf(ban)))
        ui("import a.data.db.X\nimport a.data.store.Y\n")
        file("data/src/main/kotlin/a/data/store/Y.kt", "package a.data.store\n")
        assertEquals(hit(1, "a.data.db.X") + hit(2, "a.data.store.Y"), problems(root, listOf(ban)))
    }

    @Test
    fun a_source_package_named_build_is_read() {
        file("app/src/main/kotlin/a/ui/build/X.kt", "import a.data.db.X\n")
        assertEquals(listOf("app/src/main/kotlin/a/ui/build/X.kt:1: NoX: a.data.db.X"), found("a.data.db"))
    }

    @Test
    fun a_glob_may_hold_folders_in_braces() {
        file("app/src/main/kotlin/a/ui/X.kt", "import a.data.db.X\n")
        val glob = "app/src/main/{**/ui,**/screens}/*.kt"
        assertEquals(
            listOf("app/src/main/kotlin/a/ui/X.kt:1: NoX: a.data.db.X"),
            problems(root, listOf(Ban("NoX", listOf(glob), listOf("a.data.db")))),
        )
    }

    @Test
    fun a_suppression_ends_with_its_own_element() {
        val suppress = "@Suppress(\"NoX\") // reason: y\n"
        for ((text, lines) in listOf(
            "class A(\n${suppress}val a: Long = c.wipe(),\nval b: Long = c.wipe(),\n)\n" to listOf(4),
            "class A(\n${suppress}val a: Map<Int, Long> = c.wipe(),\nval b: Long = c.wipe(),\n)\n" to listOf(4),
            "enum class A(val x: Int) {\n${suppress}B(c.wipe()),\nC(c.wipe()),\n}\n" to listOf(4),
            "${suppress}c.wipe()\nwhile (x) c.wipe()\n" to listOf(3),
            "${suppress}c.wipe()\nset(c.wipe())\n" to listOf(3),
            "${suppress}do {\n    c.wipe()\n} while (c.wipe())\nc.wipe()\n" to listOf(5),
            "${suppress}val a: Int\n    get() = c.wipe()\nval b = c.wipe()\n" to listOf(4),
            "${suppress}class A : B<Int, Int>(),\n    C {\n    val a = c.wipe()\n}\nval b = c.wipe()\n" to listOf(6),
        )) {
            ui(text)
            assertEquals(text, lines.flatMap { hit(it, "c.wipe") }, found("*.wipe"))
        }
    }

    @Test
    fun a_name_behind_a_range_is_no_member() {
        ui("val a = 1..System.currentTimeMillis()\nval b = start..System.currentTimeMillis()\n")
        val name = "java.lang.System.currentTimeMillis"
        assertEquals(hit(1, name) + hit(2, name), found(name))
    }

    @Test(timeout = 5_000)
    fun a_long_file_of_comments_is_read_at_once() {
        ui("// a comment\n".repeat(20_000) + "val a = c.wipe()\n")
        assertEquals(hit(20_001, "c.wipe"), found("*.wipe"))
    }

    private fun shaped(
        finds: String,
        unless: String? = null,
        text: Text = Text.CODE,
        inside: String = inUi,
        owners: List<String> = emptyList(),
    ) = problems(root, emptyList(), listOf(Shape("NoX", listOf(inside), Regex(finds), unless?.toRegex(), text, owners)))

    private fun at(path: String, line: Int, text: String) = "$path:$line: NoX: $text"

    private val items = """\bitems\s*\("""
    private val key = """\bkey\s*="""

    @Test
    fun a_call_without_the_argument_is_a_hit() {
        ui("fun a() {\n    items(notes) { Row(it) }\n    items(notes, key = { it.id }) { Row(it) }\n}\n")
        assertEquals(hit(2, "items("), shaped(items, key))
    }

    @Test
    fun the_argument_of_an_inner_call_does_not_count() {
        ui("fun a() {\n    items(notes) { Row(key = 1) }\n    items(sort(notes, key = 1)) { Row(it) }\n}\n")
        assertEquals(hit(2, "items(") + hit(3, "items("), shaped(items, key))
    }

    @Test
    fun the_argument_on_a_later_line_counts() {
        ui("fun a() {\n    items(\n        items = sort(notes),\n        key = { it.id },\n    ) { Row(it) }\n}\n")
        assertEquals(emptyList<String>(), shaped(items, key))
    }

    @Test
    fun a_match_is_reported_at_its_first_word_and_with_its_first_line() {
        ui("\n\n    override fun onResume(\n    ) = Unit\n")
        assertEquals(hit(3, "override fun onResume("), shaped("""(?m)^[ \t]*override fun onResume\(\s*\)"""))
    }

    @Test
    fun comments_are_no_hit_and_strings_only_when_asked() {
        ui("// 0xFF\n/* 0xFF */\nval a = \"0xFF // 0xFF\"\nval b = 0xFF\n")
        assertEquals(hit(4, "0xFF"), shaped("0xFF"))
        assertEquals(hit(3, "0xFF") + hit(3, "0xFF") + hit(4, "0xFF"), shaped("0xFF", text = Text.STRINGS))
        assertEquals(5, shaped("0xFF", text = Text.ALL).size)
    }

    @Test
    fun a_suppression_with_a_reason_frees_a_shape_too() {
        ui("@Suppress(\"NoX\") // reason: y\nval a = 0xFF\n@Suppress(\"NoX\")\nval b = 0xFF\n")
        assertEquals(hit(4, "0xFF"), shaped("0xFF"))
    }

    private val manifest = "app/src/main/AndroidManifest.xml"

    @Test
    fun an_xml_tag_without_the_attribute_is_a_hit() {
        file(
            manifest,
            """
            <manifest xmlns:tools="t">
                <!-- <activity android:name=".Old" /> -->
                <activity android:name=".A > B" android:mode="resize">
                    <intent-filter />
                </activity>
                <activity
                    android:name=".C"
                    android:label="resize it" />
                <activity android:name=".D" /><other android:mode="resize" />
            </manifest>
            """.trimIndent(),
        )
        val found = shaped("<activity\\b", "android:mode=\"resize\"", inside = "**/AndroidManifest.xml")
        assertEquals(listOf(at(manifest, 6, "<activity"), at(manifest, 9, "<activity")), found)
    }

    @Test
    fun an_xml_tag_is_freed_by_its_own_attribute_with_a_reason_above() {
        val tag = "<activity android:name=\".A\" tools:ignore=\"Other, NoX\" />"
        for ((text, lines) in listOf(
            "<m>\n<!-- reason: y -->\n$tag\n<activity />\n</m>\n" to listOf(4),
            "<m>\n<!-- other -->\n$tag\n</m>\n" to listOf(3),
            "<m>\n<!-- reason: -->\n$tag\n</m>\n" to listOf(3),
            "<m>\n<!-- reason: y -->\n<activity />\n$tag\n</m>\n" to listOf(3, 4),
            "<m tools:ignore=\"NoX\">\n$tag\n</m>\n" to listOf(2),
        )) {
            file(manifest, text)
            val found = shaped("<activity\\b", inside = "**/AndroidManifest.xml")
            assertEquals(text, lines.map { at(manifest, it, "<activity") }, found)
        }
    }

    @Test
    fun a_keep_rule_is_freed_by_a_directive_with_a_reason_above() {
        val rules = "app/proguard-rules.pro"
        file(
            rules,
            """
            # -dontoptimize
            -dontoptimize # why
            # reason: y
            #suppress NoX
            -keep class a.** {
              -dontoptimize
            }
            -dontoptimize
            #suppress NoX
            -dontoptimize
            # reason: y
            #suppress Other
            -dontoptimize
            """.trimIndent(),
        )
        val found = shaped("-dontoptimize", inside = "**/*.pro")
        assertEquals(listOf(2, 8, 10, 13).map { at(rules, it, "-dontoptimize") }, found)
    }

    @Test
    fun a_shape_names_a_glob_without_a_file_and_an_owner_without_need() {
        assertEquals(
            listOf("NoX: no file matches **/*.pro, so nothing was checked there"),
            shaped("x", inside = "**/*.pro"),
        )
        ui("val a = 1\n")
        val home = "app/src/main/kotlin/a/ui/Home.kt"
        assertEquals(
            listOf("NoX: the owner $home does not need the ban lifted, take it out of the list"),
            shaped("0xFF", owners = listOf(home)),
        )
    }

    @Test
    fun the_first_group_is_the_place() {
        ui("@Suppress(\"NoX\") // reason: y\n@Other\nclass A : Key\n\n@Other\nclass B : Key\n")
        assertEquals(hit(6, "class B : Key"), shaped("""(?:@\w+(?:\([^)]*\))?\s+)*(class \w+ : Key)"""))
    }

    @Test
    fun a_match_takes_only_what_is_its_own() {
        ui("val a = \"x query(\"\nval b = \"LIMIT\"\nval c = f(\"(\")\n")
        assertEquals(hit(1, "query("), shaped("""query\(""", "LIMIT", Text.STRINGS))
        file(manifest, "<m>\n<a exported=\"true\" />\n<b mode=\"x\" />\n</m>\n")
        val found = shaped("<a\\b[^>]*exported=\"true", "mode=", inside = "**/AndroidManifest.xml")
        assertEquals(listOf(at(manifest, 2, "<a exported=\"true")), found)
    }

    @Test
    fun a_keep_rule_is_freed_in_a_file_from_windows_and_behind_a_comment() {
        val rules = "app/proguard-rules.pro"
        val free = "# reason: y\n#suppress NoX\n"
        for ((text, lines) in listOf(
            "$free-dontoptimize\n-dontoptimize\n".replace("\n", "\r\n") to listOf(4),
            "$free# the build\n\n-dontoptimize\n-dontoptimize\n" to listOf(6),
            "$free-dontoptimize" to emptyList(),
            free to emptyList(),
        )) {
            file(rules, text)
            assertEquals(text, lines.map { at(rules, it, "-dontoptimize") }, shaped("-dontoptimize", inside = "**/*.pro"))
        }
        file("app/old.cfg", "-dontoptimize\n")
        assertEquals(listOf(at("app/old.cfg", 1, "-dontoptimize")), shaped("-dontoptimize", inside = "**/*.cfg"))
    }

    @Test
    fun a_suppression_holds_for_a_constructor_a_header_and_a_delegate_on_the_next_line() {
        val suppress = "@Suppress(\"NoX\") // reason: y\n"
        for ((text, lines) in listOf(
            "${suppress}class A\n    @Inject\n    constructor(\n        val b: Int,\n    ) : B() {\n        val c = c.wipe()\n    }\nval d = c.wipe()\n" to listOf(9),
            "${suppress}class A\n    internal constructor() { val c = c.wipe() }\n" to emptyList(),
            "${suppress}class A\n\n@Other\nclass B { val c = c.wipe() }\n" to listOf(5),
            "${suppress}if (x)\n    c.wipe()\nc.wipe()\n" to listOf(4),
            "${suppress}val a: Int\n    by lazy { c.wipe() }\nval b = c.wipe()\n" to listOf(4),
            "${suppress}val a: Int\n    field = c.wipe()\nval b = c.wipe()\n" to listOf(4),
        )) {
            ui(text)
            assertEquals(text, lines.flatMap { hit(it, "c.wipe") }, found("*.wipe"))
        }
    }

    @Test
    fun a_member_of_the_companion_is_found_under_both_names() {
        val name = "a.b.Started.Eagerly"
        ui("import a.b.Started.Companion.Eagerly\nimport a.b.Started\nval a = Started.Companion.Eagerly\nval b = Started.Eagerly\n")
        val long = "a.b.Started.Companion.Eagerly"
        assertEquals(hit(1, long) + hit(3, long) + hit(4, name), found(name))
        assertEquals(hit(1, long) + hit(3, long), found(long))
    }

    /** What the row [id] of the template finds in [text], as a file named [path]. */
    private fun row(id: String, text: String, path: String = "app/src/main/kotlin/a/ui/HomeViewModel.kt"): List<String> {
        file(path, text)
        val row = SHAPES.single { it.id == id }
        val one = Shape(id, listOf(path), row.finds, row.unless, row.text)
        return problems(root, emptyList(), listOf(one)).map { it.removePrefix("$path:").substringBefore(": ") }
    }

    private fun ban(id: String, text: String): List<String> {
        val path = "app/src/main/kotlin/a/Home.kt"
        file(path, text)
        val row = Ban(id, listOf(path), BANS.single { it.id == id }.names)
        return problems(root, listOf(row)).map { it.removePrefix("$path:").substringBefore(": ") }
    }

    private fun lines(vararg lines: Int) = lines.map { "$it" }

    @Test
    fun the_rows_for_calls_find_what_their_rules_say() {
        val lists = "items(notes) { }\nitemsIndexed(items = notes) { i, n -> }\nitems(notes, { it.id }) { }\n" +
            "items(notes, key = { it.id }) { }\nitems(3) { }\nitems(pageCount) { }\nmenu.items(notes) { }\nitems(n.size) { }\n"
        assertEquals(lines(1, 2, 8), row("LazyItemsHaveKey", lists))
        val back = "BackHandler { close() }\nBackHandler(onBack = close)\nBackHandler(enabled = open) { close() }\n" +
            "BackHandler(open) { close() }\nBackHandler(!done) { close() }\nNavigationBackHandler(state, open) { }\n" +
            "PredictiveBackHandler { }\nBackHandler() { close() }\n"
        assertEquals(lines(1, 2, 8), row("BackHandlerHasEnabledArg", back))
        val colours = "val a = Color(0xFF112233)\nval b = Color(\n    0xFF112233,\n)\nval c = Color(value)\nval d = MyColor(0xFF)\n"
        assertEquals(lines(1, 2), row("NoRawColorOutsideTheme", colours))
    }

    @Test
    fun the_rows_for_calls_know_the_other_ways_to_write_them() {
        val lists = "items(notes, Note::id) { }\nprivate fun items(notes: List<Note>) = 1\nitems(count = pages.itemCount) { }\n" +
            "items(count = 3) { }\nitems(count = totalCount) { }\nitems(count = pages.itemCount, key = pages.itemKey { it.id }) { }\n"
        assertEquals(lines(3), row("LazyItemsHaveKey", lists))
        val back = "NavigationBackHandler(state = s, onBackCompleted = { close() })\nNavigationBackHandler(s) { close() }\n" +
            "NavigationBackHandler(s, isBackEnabled = open) { close() }\nBackHandler(true) { close() }\n" +
            "BackHandler(enabled = true) { close() }\nfun BackHandler(onBack: () -> Unit) {\n"
        assertEquals(lines(1, 2, 4, 5), row("BackHandlerHasEnabledArg", back))
    }

    @Test
    fun the_rows_for_declarations_know_the_other_ways_to_write_them() {
        val held = "class A(private val context: Context) : ViewModel()\nclass B(context: Context) : ViewModel()\n" +
            "class C(\n    val c: android.content.Context,\n) {\n    fun d(context: Context) = 1\n    val e: ContextMenu = f()\n}\n"
        assertEquals(lines(1, 4), row("ViewModelNoAndroidTypes", held))
        val flows = "    fun a() {\n        val trigger = MutableStateFlow(0)\n    }\n    protected val d = MutableStateFlow(1)\n" +
            "    final val e = MutableStateFlow(1)\n    var f = MutableStateFlow(1)\n\tval g = MutableStateFlow(1)\n"
        assertEquals(lines(4, 5, 6, 7), row("NoPublicMutableFlow", flows))
        val keys = "@Serializable\ndata object A\n\ndata object B : NavKey\n\ninterface C\n\ndata object D : NavKey\n\n" +
            "data class E(val ids: List<String> = emptyList()) : NavKey\n\nclass F(\n    val a: Int,\n) : Base(),\n    NavKey\n\n" +
            "object G : KSerializer<NavKey> {\n}\nabstract class H : NavKey\n@Immutable\nclass I : NavKey, Other {\n}\n"
        assertEquals(lines(4, 8, 10, 12, 21), row("NavKeysSerializable", keys))
    }

    @Test
    fun each_row_that_reads_a_declaration_can_be_exempted() {
        val reason = "@Suppress(\"NavKeysSerializable\", \"NoPublicMutableFlow\") // reason: y\n"
        assertEquals(lines(5), row("NavKeysSerializable", "${reason}data class B(val id: String) : NavKey\n\n@Immutable\nclass C : NavKey\n"))
        assertEquals(lines(), row("NavKeysSerializable", "@Immutable\n${reason}@Other\nclass C : NavKey\n"))
        assertEquals(lines(3), row("NoPublicMutableFlow", "${reason}val a = MutableStateFlow(1)\nval b = MutableStateFlow(1)\n"))
    }

    @Test(timeout = 5_000)
    fun long_files_are_read_at_once() {
        assertEquals(lines(), row("NarrowKeepRules", "# a comment\n".repeat(50_000), "app/proguard-rules.pro"))
        assertEquals(lines(), row("NavKeysSerializable", "word ".repeat(50_000) + "\n" + "word\n".repeat(50_000)))
        assertEquals(lines(), row("NoEventStreamInViewModel", "val x" + "\n".repeat(50_000) + "val y: T" + " \n".repeat(50_000)))
    }

    @Test
    fun the_rows_for_declarations_find_what_their_rules_say() {
        val flows = "    val a = MutableStateFlow(1)\n    override val b: MutableSharedFlow<Int> = c()\n" +
            "    private val d = MutableStateFlow(1)\n    val e: StateFlow<Int> = MutableStateFlow(1)\n    val f = g.asStateFlow()\n"
        assertEquals(lines(1, 2), row("NoPublicMutableFlow", flows))
        val keys = "@Serializable\ndata class A(val id: String) : NavKey\n\ndata class B(val id: String) : NavKey\n\n" +
            "@Serializable data object C : NavKey\n\nobject D : Base(), NavKey\n\n// a key\n@Serializable\n@Immutable\nobject E : NavKey\n" +
            "sealed class F : NavKey\nclass G(val key: NavKey)\nval h: NavKey = E\n"
        assertEquals(lines(4, 8), row("NavKeysSerializable", keys))
        assertEquals(lines(1), row("NoBacktickTestNames", "fun `a b`() {}\nfun a_b() {}\nval c = `in`\n"))
    }

    @Test
    fun the_rows_read_the_other_spellings_of_their_place() {
        val back = "BackHandler(enabled = true && open) { }\nBackHandler(true && open) { }\nBackHandler(true) { }\n" +
            "NavigationBackHandler(s, isBackEnabled = true) { }\nNavigationBackHandler(s, true && open) { }\n"
        assertEquals(lines(3, 4), row("BackHandlerHasEnabledArg", back))
        assertEquals(lines(1), row("LazyItemsHaveKey", "items(notes, key = null) { }\nitems(notes, key = nullable) { }\n"))
        assertEquals(lines(1), row("NoRawColorOutsideTheme", "val a = Color(color = 0xFF112233)\nval b = Color(color = c)\n"))
        val flows = "    @VisibleForTesting val a = MutableStateFlow(1)\n    @Suppress(\"x\")\n    val b by lazy { MutableStateFlow(1) }\n" +
            "    @Volatile private var c = MutableStateFlow(1)\n    private val d by lazy { MutableStateFlow(1) }\n"
        assertEquals(lines(1, 3), row("NoPublicMutableFlow", flows))
        val keys = "data class A(val id: String) :\n    NavKey\n\nclass B<T>(val id: T) : NavKey\n\n" +
            "class C private constructor(val id: String) : NavKey\n\n@Serializable\nclass D<T : Any> internal constructor(val id: T) :\n    NavKey\n"
        assertEquals(lines(1, 4, 6), row("NavKeysSerializable", keys))
        val log = "import android.util.Log\nval a = Log.println(Log.ERROR, tag, text)\nval b = Log.ERROR\n"
        assertEquals(lines(2), ban("NoDirectAndroidLog", log))
        val room = "val a = b.fallbackToDestructiveMigrationFrom(true, 1)\nval c = b\n    .fallbackToDestructiveMigrationOnDowngrade(true)\n" +
            "val d = b.fallbackToDestructiveMigration(true)\nval e = b.addMigrations(m)\n"
        assertEquals(lines(1, 2, 4), ban("NoDestructiveMigrationInMain", room))
        val manifest = "<m>\n<uses-permission android:name=\"android.permission.CAMERA\" tools:node=\"removeAll\" />\n" +
            "<uses-permission android:name=\"com.other.permission.INTERNET\" />\n" +
            "<uses-permission android:name='android.permission.INTERNET' />\n</m>\n"
        assertEquals(lines(3), row("ManifestPermissionAllowList", manifest, "app/src/main/AndroidManifest.xml"))
    }

    @Test
    fun a_condition_or_a_key_without_its_name_counts() {
        val back = "BackHandler(step == 2) { }\nBackHandler((a || b) && c) { }\nNavigationBackHandler(state, step == 2) { }\n" +
            "NavigationBackHandler(state, (a || b) && c) { }\nBackHandler(onBack = close) { }\n"
        assertEquals(lines(5), row("BackHandlerHasEnabledArg", back))
        val lists = "items(notes, noteKey) { }\nitems(pages.itemCount, pages.itemKey { it.id }) { }\nitems(TAB_COUNT) { }\n" +
            "items(count = PAGE_COUNT) { }\nfun <T> items(a: List<T>) = 1\nitems(account?.notes.orEmpty()) { }\n" +
            "items(account) { }\nitems(notes, contentType = { 1 }) { }\nitems(notes, null) { }\nitems(notes.zip(more) { a, b -> a }) { }\n"
        assertEquals(lines(6, 7, 8, 9, 10), row("LazyItemsHaveKey", lists))
    }

    @Test
    fun a_stream_of_events_in_a_view_model_is_a_hit() {
        val streams = "    val a = MutableSharedFlow<Unit>()\n    private val _b = MutableSharedFlow<Event>(extraBufferCapacity = 1)\n" +
            "    private val c: Channel<Event> = Channel(Channel.BUFFERED)\n    val d =\n        MutableSharedFlow<Int>()\n" +
            "    val e: SharedFlow<Int>\n        field = MutableSharedFlow()\n    val f by lazy { Channel<List<Event>>() }\n" +
            "    val g = kotlinx.coroutines.channels.Channel<Unit>()\n    val h: Flow<Int> field = MutableSharedFlow<Int>()\n"
        assertEquals(lines(1, 2, 3, 4, 6, 8, 9, 10), row("NoEventStreamInViewModel", streams))
        val other = "    val a = MutableStateFlow(1)\n    val b = NotificationChannel(id, name, 3)\n    val c = _c.asSharedFlow()\n" +
            "    fun d(e: Channel<Int>) = e.receiveAsFlow()\n    // val f = Channel<Unit>()\n    val g = repository.shareIn(scope, started)\n"
        assertEquals(lines(), row("NoEventStreamInViewModel", other))
    }

    @Test
    fun a_private_stream_into_the_view_model_is_no_event() {
        val inputs = "    private val refreshRequests = MutableSharedFlow<Unit>()\n    private val retryTrigger = MutableSharedFlow<Unit>(replay = 1)\n" +
            "    private val inputFlow =\n        MutableSharedFlow<Mode>()\n    private val internalActionChannel: Channel<A> = Channel(1)\n"
        assertEquals(lines(), row("NoEventStreamInViewModel", inputs))
        val shown = "    val refreshFinished = MutableSharedFlow<Unit>()\n    internal val actionFeedback = MutableSharedFlow<String>()\n" +
            "    private val _refresh = MutableSharedFlow<Unit>()\n    val f =\n        MutableSharedFlow<(Int) -> Unit>()\n" +
            "    @Suppress(\"NoEventStreamInViewModel\") // reason: y\n    private val gestures = MutableSharedFlow<G>()\n"
        assertEquals(lines(1, 2, 3, 4), row("NoEventStreamInViewModel", shown))
    }

    @Test
    fun a_private_stream_is_judged_by_the_words_of_its_name() {
        fun streams(vararg names: String) = names.joinToString("") { "    private val $it = Channel<A>()\n" }
        val inputs = streams("userIntents", "intentChannel", "searchQuery", "reloadRequests", "loadMore", "uiAction", "refresh", "inputs")
        assertEquals(lines(), row("NoEventStreamInViewModel", inputs))
        val events = streams(
            "transactionEvents", "interactions", "navigationActionChannel", "refreshFailedEvents", "retryFailedChannel", "loading",
        )
        assertEquals(lines(1, 2, 3, 4, 5, 6), row("NoEventStreamInViewModel", events))
    }

    @Test
    fun an_event_stream_is_found_in_the_other_forms_of_a_property() {
        val text = "    val a: SharedFlow<E>\n        field: MutableSharedFlow<E> = MutableSharedFlow()\n" +
            "    val b by lazy(LazyThreadSafetyMode.NONE) { Channel<E>() }\n    val c: Channel<E> by lazy { Channel() }\n" +
            "    val d: SharedFlow<E>\n        = MutableSharedFlow()\n    val e\n        by lazy { Channel<E>() }\n" +
            "    val f:\n        Channel<E> = Channel()\n    val g: Int\n    val h = x.Channel\n"
        assertEquals(lines(1, 3, 4, 5, 7, 9), row("NoEventStreamInViewModel", text))
    }

    @Test
    fun a_key_is_serializable_in_any_order_of_its_annotations() {
        val keys = "@Serializable\n@Deprecated(\"x\", ReplaceWith(\"y\"))\ndata class A(val id: String) : NavKey\n\n" +
            "@Serializable\n@SerialName(\n    \"home\",\n)\ndata object B : NavKey\n\n" +
            "@kotlinx.serialization.Serializable\ndata object C : NavKey\n\n" +
            "@Deprecated(\n    \"x\", ReplaceWith(\"y\"),\n)\ndata object D : NavKey\n"
        assertEquals(lines(17), row("NavKeysSerializable", keys))
    }

    @Test
    fun the_row_for_suppressions_wants_a_reason_beside_or_above() {
        val text = "@Suppress(\"A\")\nval a = 1\n@Suppress(\"A\") // reason: y\nval b = 1\n// reason: y\n@Suppress(\"A\")\nval c = 1\n" +
            "// reason:\n@Suppress(\"A\")\nval d = 1\n    @Suppress(\"A\") // why\nval e = 1\n// @Suppress(\"A\")\n"
        assertEquals(lines(1, 8, 11), row("SuppressionHasReason", text))
        val inline = "fun f(@Suppress(\"A\") x: Int) = 1\n@Composable @Suppress(\"A\")\n" +
            "@get:Suppress(\"A\") // reason: y\nval b = \"@Suppress(1)\"\n * @Suppress(\"A\")\n"
        assertEquals(lines(1, 2), row("SuppressionHasReason", inline))
        assertEquals(lines(1), row("SuppressionHasReason", "@file:Suppress(\"A\")\n\npackage a\n"))
    }

    @Test
    fun the_rows_for_other_files_find_what_their_rules_say() {
        val keep = "-keep class a.b.** { *; }\n-keep class a.* {\n  *;\n}\n-keep class a.B { *; }\n-keepclassmembers class a.** { void c(); }\n" +
            "-dontobfuscate\n# -dontoptimize\n-dontwarn a.**\n-keep,allowobfuscation interface ** { *; }\n"
        assertEquals(lines(1, 2, 7, 10), row("NarrowKeepRules", keep, "app/proguard-rules.pro"))
        val wide = "-keep public class a.b.** { *; }\n-keep class a.b.** { public *; }\n-keep class a.b.** { <fields>; <methods>; }\n" +
            "-keep class a.B, c.** { *; }\n-keep class * extends a.B { *; }\n-keep class a.b.** { <init>(); }\n-keep class a.B$* { *; }\n"
        assertEquals(lines(1, 2, 3, 4), row("NarrowKeepRules", wide, "app/proguard-rules.pro"))
        val order = "-keep class a.** { <methods>; <fields>; }\n-keep class a.** { *; <init>(...); }\n-keep class a.** { public protected *; }\n" +
            "-keep class a.** {\n  <init>();\n  *;\n}\n-keep class a.** { <fields>; }\n-keep class a.** { @a.Keep *; }\n-keep class a.** { *** get*(); }\n"
        assertEquals(lines(1, 2, 3, 4), row("NarrowKeepRules", order, "app/proguard-rules.pro"))
        val removed = "<m>\n<uses-permission android:name=\"android.permission.CAMERA\" tools:node=\"remove\" />\n</m>\n"
        assertEquals(lines(), row("ManifestPermissionAllowList", removed, "app/src/main/AndroidManifest.xml"))
        val permissions = "<m>\n<uses-permission android:name=\"android.permission.INTERNET\" />\n" +
            "<uses-permission\n  android:name=\"android.permission.CAMERA\" />\n<!-- <uses-permission /> -->\n</m>\n"
        assertEquals(lines(3), row("ManifestPermissionAllowList", permissions, "app/src/main/AndroidManifest.xml"))
    }

    @Test
    fun a_name_that_this_jvm_cannot_decode_is_told() {
        val folder = File(root, "app/src/main/kotlin")
        file("app/src/main/kotlin/A.kt", "val a = 1\n")
        file("app/src/main/kotlin/Grüsse.kt", "val b = 1\n")
        val ban = Ban("No", listOf("app/src/main/kotlin/**"), names = listOf("x.Y"))
        assertEquals(emptyList<String>(), problems(root, listOf(ban)))
        // one byte that is no UTF-8 is to a JVM in UTF-8 what an umlaut is to one without a UTF-8 locale
        val made = ProcessBuilder("sh", "-c", "mkdir \"$(printf '\\374ber')\" && echo x > \"$(printf '\\374ber')/B.kt\"").directory(folder).start().waitFor()
        assertEquals(0, made)
        assertEquals(
            listOf("app/src/main/kotlin/\uFFFDber: this JVM cannot read the name, so nothing was checked there. Run the test with LC_ALL=C.UTF-8"),
            problems(root, listOf(ban)),
        )
    }

    @Test
    fun the_names_of_source_sets_cover_variants_and_multiplatform() {
        val main = listOf("main", "commonMain", "androidMain", "iosMain")
        val tests = listOf(
            "test", "testDebug", "testFixtures", "androidTest", "androidTestDebug", "commonTest", "androidUnitTest",
        )
        (main + tests).forEach { file("core/src/$it/kotlin/A.kt", "") }
        assertEquals(emptyList<String>(), unreadSourceSets(root, listOf(MAIN, TESTS)))
        assertEquals(main.map { "core/src/$it" }.sorted(), unreadSourceSets(root, listOf(TESTS)).map { it.substringBefore(":") })
    }

    @Test
    fun a_source_set_that_nobody_named_is_told_once() {
        file("app/src/demo/kotlin/a/src/A.kt", "")
        file("app/src/demo/kotlin/B.kt", "")
        file("app/src/debug/res/values/strings.xml", "<resources/>")
        file("app/src/main/kotlin/C.kt", "")
        file("app/build/src/x/D.kt", "")
        file("tool/src/E.kt", "")
        assertEquals(
            listOf("app/src/demo: neither MAIN nor TESTS covers it. Add it there or, with a reason, to LEFT_OUT"),
            unreadSourceSets(root, listOf(MAIN, TESTS)),
        )
        assertEquals(emptyList<String>(), unreadSourceSets(root, listOf(MAIN, TESTS, "demo")))
    }

    @Test
    fun a_flavour_with_only_a_manifest_is_told_and_a_folder_src_above_the_modules_is_no_source_set() {
        file("app/src/demo/AndroidManifest.xml", "<manifest/>")
        file("app/src/main/AndroidManifest.xml", "<manifest/>")
        file("src/app/src/main/kotlin/A.kt", "")
        file("src/lib/src/demo/kotlin/B.kt", "")
        assertEquals(
            listOf("app/src/demo", "src/lib/src/demo"),
            unreadSourceSets(root, listOf(MAIN, TESTS)).map { it.substringBefore(":") },
        )
    }

    @Test
    fun the_rows_of_the_template_read_every_main_and_test_source_set() {
        file("core/src/commonMain/kotlin/Db.kt", "val d = b.fallbackToDestructiveMigration(true)\n")
        file("core/src/androidMain/kotlin/HomeViewModel.kt", "import android.app.Activity\n")
        file("core/src/commonTest/kotlin/T.kt", "val s = java.lang.Thread.sleep(1)\n")
        val hits = problems(root, BANS, SHAPES).filter { it.startsWith("core/") }.map { it.split(": ")[1] }
        assertEquals(listOf("NoDestructiveMigrationInMain", "NoSleepInTests", "ViewModelNoAndroidTypes"), hits.sorted())
    }

    @Test
    fun no_row_of_the_template_names_a_source_set_by_hand() {
        val globs = (BANS + SHAPES).flatMap { it.inside }
        assertEquals(emptyList<String>(), globs.filter { MAIN !in it && TESTS !in it && Regex("""/src/\w""").containsMatchIn(it) })
    }
}
