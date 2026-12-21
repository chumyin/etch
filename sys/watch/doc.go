// Package watch observes recursive filesystem changes using native OS
// notifications without CGO.
//
// Each supported desktop platform uses its native recursive or multiplexed
// kernel mechanism and avoids busy polling or idle wakeups:
//
//   - macOS: CoreServices FSEvents bound via purego on a dedicated serial
//     libdispatch queue. A single stream observes arbitrarily deep directory
//     trees without per-directory file descriptors.
//   - Windows: overlapped ReadDirectoryChangesW with subtree watching and
//     CancelIoEx for immediate shutdown.
//   - Linux: recursive inotify multiplexed with epoll and an eventfd wakeup
//     descriptor, automatically watching newly created subdirectories.
//
// Other platforms return [ErrUnsupported] from [Open].
//
// Call [Open] with one or more root directories, consume [Event] values from
// [Watcher.Events], and stop observation by canceling the context or calling
// [Watcher.Close]. When the OS or internal event queue overflows, the watcher
// delivers an [Event] with [Event.Overflow] set (and [OpOverflow] in
// [Event.Op]) so consumers can rescan the affected directory or root.
package watch
