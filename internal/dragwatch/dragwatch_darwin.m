#import <Cocoa/Cocoa.h>

extern void goDragWatchEvent(int kind);

enum {
    dragWatchEventStarted = 1,
    dragWatchEventEnded = 2,
};

static NSString *const finderBundleID = @"com.apple.finder";

static id globalMonitor;
static id localMonitor;
static NSInteger downChangeCount = -1;
static BOOL dragging;

static void handleEvent(NSEvent *event) {
    switch (event.type) {
    case NSEventTypeLeftMouseDown:
        if (dragging) {
            dragging = NO;
            goDragWatchEvent(dragWatchEventEnded);
        }
        downChangeCount = [NSPasteboard pasteboardWithName:NSPasteboardNameDrag].changeCount;
        break;
    case NSEventTypeLeftMouseDragged: {
        if (dragging || downChangeCount < 0) {
            return;
        }
        NSPasteboard *pasteboard = [NSPasteboard pasteboardWithName:NSPasteboardNameDrag];
        if (pasteboard.changeCount == downChangeCount) {
            return;
        }
        if (![pasteboard.types containsObject:NSPasteboardTypeFileURL]) {
            return;
        }
        NSString *bundleID = [NSWorkspace sharedWorkspace].frontmostApplication.bundleIdentifier;
        if (![bundleID isEqualToString:finderBundleID]) {
            return;
        }
        dragging = YES;
        goDragWatchEvent(dragWatchEventStarted);
        break;
    }
    case NSEventTypeLeftMouseUp:
        downChangeCount = -1;
        if (dragging) {
            dragging = NO;
            goDragWatchEvent(dragWatchEventEnded);
        }
        break;
    default:
        break;
    }
}

static void runOnMainThread(dispatch_block_t block) {
    if ([NSThread isMainThread]) {
        block();
    } else {
        dispatch_sync(dispatch_get_main_queue(), block);
    }
}

void dragwatchInstall(void) {
    runOnMainThread(^{
        if (globalMonitor != nil || localMonitor != nil) {
            return;
        }
        NSEventMask mask = NSEventMaskLeftMouseDown | NSEventMaskLeftMouseDragged | NSEventMaskLeftMouseUp;
        // 全局监听收不到发给本应用窗口的事件，所以悬浮窗上的松开要靠本地监听。
        globalMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:mask handler:^(NSEvent *event) {
            handleEvent(event);
        }];
        localMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:mask handler:^NSEvent *(NSEvent *event) {
            handleEvent(event);
            return event;
        }];
        downChangeCount = -1;
        dragging = NO;
    });
}

void dragwatchRemove(void) {
    runOnMainThread(^{
        if (globalMonitor != nil) {
            [NSEvent removeMonitor:globalMonitor];
            globalMonitor = nil;
        }
        if (localMonitor != nil) {
            [NSEvent removeMonitor:localMonitor];
            localMonitor = nil;
        }
        downChangeCount = -1;
        dragging = NO;
    });
}
