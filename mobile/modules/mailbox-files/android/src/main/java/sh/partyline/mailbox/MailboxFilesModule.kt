package sh.partyline.mailbox

import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import android.system.Os
import java.io.File

class MailboxFilesModule : Module() {
  override fun definition() = ModuleDefinition {
    Name("MailboxFiles")
    AsyncFunction("prepare") { path: String ->
      Os.umask(0x3f) // 0077: also applies to SQLite's future journal files.
      val directory = File(path)
      check(directory.isDirectory || directory.mkdirs()) { "Cannot create mailbox directory" }
      Os.chmod(path, 0x1c0) // 0700
      directory.listFiles()?.forEach { Os.chmod(it.path, 0x180) } // 0600
    }
  }
}
