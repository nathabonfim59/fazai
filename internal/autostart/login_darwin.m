//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <ServiceManagement/ServiceManagement.h>
#include "login_darwin.h"

// Every entry point has a pool of its own and lets no exception out: it runs on a goroutine's thread.

static char *fz_login_message(NSString *s) {
	return strdup(s.UTF8String ?: "unknown error");
}

int fz_login_bundled(void) {
	@autoreleasepool {
		NSBundle *b = NSBundle.mainBundle;
		return b.bundleIdentifier != nil && [b.bundlePath.pathExtension isEqualToString:@"app"];
	}
}

int fz_login_status(void) {
	@autoreleasepool {
		return (int)SMAppService.mainAppService.status;
	}
}

static char *fz_login_change(BOOL on) {
	@autoreleasepool {
		@try {
			NSError *e = nil;
			SMAppService *s = SMAppService.mainAppService;
			if (on ? [s registerAndReturnError:&e] : [s unregisterAndReturnError:&e]) return NULL;
			return fz_login_message(e.localizedDescription);
		} @catch (NSException *e) {
			return fz_login_message(e.reason);
		}
	}
}

char *fz_login_register(void) {
	return fz_login_change(YES);
}

char *fz_login_unregister(void) {
	return fz_login_change(NO);
}

void fz_login_settings(void) {
	@autoreleasepool {
		[SMAppService openSystemSettingsLoginItems];
	}
}
