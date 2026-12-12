//go:build darwin

package floating

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>

static char* innershareCursorScreenID(void) {
	char *result = NULL;
	@autoreleasepool {
		NSPoint point = [NSEvent mouseLocation];
		for (NSScreen *screen in [NSScreen screens]) {
			if (NSPointInRect(point, screen.frame)) {
				NSNumber *number = [[screen deviceDescription] objectForKey:@"NSScreenNumber"];
				if (number != nil) {
					result = strdup([[number stringValue] UTF8String]);
				}
				break;
			}
		}
	}
	return result;
}
*/
import "C"

import "unsafe"

func cursorScreenID() string {
	value := C.innershareCursorScreenID()
	if value == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(value))
	return C.GoString(value)
}

func cursorPosition() (int, int, bool) { return 0, 0, false }
