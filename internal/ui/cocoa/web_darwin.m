//go:build darwin && cgo

#import <Network/Network.h>
#import <WebKit/WebKit.h>
#include <libproc.h>
#include <sys/resource.h>
#include "clipboard.h"
#include "native.h"
#include "view_native.h"
#include "web.h"

// Go, called on the main thread.
extern void fz_ui_go_web_rules(uint64_t id, char *err);
extern int fz_ui_go_web_navigate(uint64_t web, char *uri, int main);
extern int fz_ui_go_web_response(uint64_t web, char *uri);
extern void fz_ui_go_web_finished(uint64_t web);
extern void fz_ui_go_web_failed(uint64_t web, char *uri, char *why);
extern void fz_ui_go_web_gone(uint64_t web);
extern int fz_ui_go_web_take(uint64_t web, size_t size, int ours);
extern void fz_ui_go_web_message(uint64_t web, char *text, size_t size);
extern void fz_ui_go_web_called(uint64_t web);
extern void fz_ui_go_web_request(uint64_t web, uint64_t task, char *method, char *uri, char *span);
extern void fz_ui_go_web_dropped(uint64_t web, uint64_t task);

// WebKit's own names for what its public interface leaves out, as in its source since the version
// of macOS 14 (WKPreferencesPrivate.h, WKWebViewConfigurationPrivate.h, WKWebViewPrivate.h). Each
// is looked for before it is used: without those in fz_ui_web_missing no page is shown.
@interface NSObject (FZUIFeature)
- (NSString *)key;
@end
@interface WKPreferences (FZUI)
+ (NSArray *)_features;
- (BOOL)_isEnabledForFeature:(id)feature;
- (void)_setEnabled:(BOOL)on forFeature:(id)feature;
@end
@interface WKWebViewConfiguration (FZUI)
- (void)_setAllowedNetworkHosts:(NSSet<NSString *> *)hosts;
- (void)_setOverrideContentSecurityPolicy:(NSString *)policy;
- (void)_setMediaCaptureEnabled:(BOOL)on;
- (void)_setAllowsMetaRefresh:(BOOL)on;
- (void)_setServiceControlsEnabled:(BOOL)on;
- (void)setWritingToolsBehavior:(NSInteger)behavior;
- (void)_setDrawsBackground:(BOOL)on;
@end
@interface WKWebView (FZUI)
- (pid_t)_webProcessIdentifier;
- (pid_t)_gpuProcessIdentifier;
- (void)_killWebContentProcessAndResetState;
@end

char *fz_ui_web_missing(void) {
	FZ_UI_TRY
		if (![WKPreferences respondsToSelector:@selector(_features)] ||
		    ![WKPreferences instancesRespondToSelector:@selector(_setEnabled:forFeature:)] ||
		    ![WKPreferences instancesRespondToSelector:@selector(_isEnabledForFeature:)])
			return fz_ui_error(@"it doesn't let its features be turned off");
		for (NSString *s in @[ @"_setAllowedNetworkHosts:", @"_setOverrideContentSecurityPolicy:" ])
			if (![WKWebViewConfiguration instancesRespondToSelector:NSSelectorFromString(s)])
				return fz_ui_error(@"it can't be cut off from the network");
		for (NSString *s in @[ @"_webProcessIdentifier", @"_gpuProcessIdentifier", @"_killWebContentProcessAndResetState" ])
			if (![WKWebView instancesRespondToSelector:NSSelectorFromString(s)])
				return fz_ui_error(@"its processes can't be watched");
	FZ_UI_CATCH
}

// ---- The block list ----

static WKContentRuleList *fz_ui_rules; // main thread

void fz_ui_web_rules(uint64_t id, const char *json, const char *folder) {
	NSString *rules = @(json), *dir = @(folder);
	dispatch_async(dispatch_get_main_queue(), ^{
		@autoreleasepool { @try {
			WKContentRuleListStore *store = [WKContentRuleListStore storeWithURL:[NSURL fileURLWithPath:dir isDirectory:YES]];
			[store compileContentRuleListForIdentifier:@"fazai-page"
					    encodedContentRuleList:rules
						 completionHandler:^(WKContentRuleList *list, NSError *err) {
							 fz_ui_rules = list;
							 NSString *why = list ? @"" : err.localizedDescription ?: @"no list";
							 fz_ui_go_web_rules(id, (char *)why.UTF8String);
						 }];
		} @catch (NSException *e) {
			fz_ui_go_web_rules(id, (char *)(e.reason ?: @"an exception").UTF8String);
		} }
	});
}

// ---- What a page asks for ----

@interface FZUIWeb : WKWebView
@end

// Answers for one page. WebKit holds it, so it holds the page only weakly.
@interface FZUIWebGuard : NSObject <WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler, WKURLSchemeHandler>
@property(nonatomic) uint64_t ident; // 0 once the page is being ended
@property(nonatomic) uint64_t lastTask;
@property(nonatomic) NSMutableDictionary<NSNumber *, id<WKURLSchemeTask>> *tasks;
@property(nonatomic) BOOL hold;
@property(nonatomic, weak) FZUIWeb *web;
@property(nonatomic, weak) NSMenu *menu; // the one the page has open
@end

@implementation FZUIWebGuard
- (void)webView:(WKWebView *)w
	decidePolicyForNavigationAction:(WKNavigationAction *)a
			decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
	BOOL ok = self.ident && !a.shouldPerformDownload && a.targetFrame &&
		  fz_ui_go_web_navigate(self.ident, (char *)(a.request.URL.absoluteString.UTF8String ?: ""), a.targetFrame.mainFrame);
	decide(ok ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}
- (void)webView:(WKWebView *)w
	decidePolicyForNavigationResponse:(WKNavigationResponse *)r
			  decisionHandler:(void (^)(WKNavigationResponsePolicy))decide {
	BOOL ok = self.ident && r.forMainFrame && r.canShowMIMEType &&
		  fz_ui_go_web_response(self.ident, (char *)(r.response.URL.absoluteString.UTF8String ?: ""));
	decide(ok ? WKNavigationResponsePolicyAllow : WKNavigationResponsePolicyCancel);
}
- (void)webView:(WKWebView *)w didFinishNavigation:(WKNavigation *)n {
	if (self.ident) fz_ui_go_web_finished(self.ident);
}
- (void)failed:(NSError *)err {
	NSString *uri = err.userInfo[NSURLErrorFailingURLStringErrorKey];
	if (self.ident)
		fz_ui_go_web_failed(self.ident, (char *)(uri.UTF8String ?: ""), (char *)(err.localizedDescription.UTF8String ?: ""));
}
- (void)webView:(WKWebView *)w didFailProvisionalNavigation:(WKNavigation *)n withError:(NSError *)err {
	[self failed:err];
}
- (void)webView:(WKWebView *)w didFailNavigation:(WKNavigation *)n withError:(NSError *)err {
	[self failed:err];
}
- (void)webViewWebContentProcessDidTerminate:(WKWebView *)w {
	if (self.ident) fz_ui_go_web_gone(self.ident);
}
- (void)webView:(WKWebView *)w
	didReceiveAuthenticationChallenge:(NSURLAuthenticationChallenge *)c
			completionHandler:(void (^)(NSURLSessionAuthChallengeDisposition, NSURLCredential *))answer {
	answer(NSURLSessionAuthChallengeCancelAuthenticationChallenge, nil);
}
- (void)webView:(WKWebView *)w navigationAction:(WKNavigationAction *)a didBecomeDownload:(WKDownload *)d {
	[d cancel:nil];
}
- (void)webView:(WKWebView *)w navigationResponse:(WKNavigationResponse *)r didBecomeDownload:(WKDownload *)d {
	[d cancel:nil];
}

- (WKWebView *)webView:(WKWebView *)w
	createWebViewWithConfiguration:(WKWebViewConfiguration *)c
		   forNavigationAction:(WKNavigationAction *)a
			windowFeatures:(WKWindowFeatures *)f {
	return nil;
}
- (void)webView:(WKWebView *)w
	runJavaScriptAlertPanelWithMessage:(NSString *)m
			  initiatedByFrame:(WKFrameInfo *)f
			 completionHandler:(void (^)(void))done {
	done();
}
- (void)webView:(WKWebView *)w
	runJavaScriptConfirmPanelWithMessage:(NSString *)m
			    initiatedByFrame:(WKFrameInfo *)f
			   completionHandler:(void (^)(BOOL))done {
	done(NO);
}
- (void)webView:(WKWebView *)w
	runJavaScriptTextInputPanelWithPrompt:(NSString *)p
				  defaultText:(NSString *)t
			     initiatedByFrame:(WKFrameInfo *)f
			    completionHandler:(void (^)(NSString *))done {
	done(nil);
}
- (void)webView:(WKWebView *)w
	runOpenPanelWithParameters:(WKOpenPanelParameters *)p
		  initiatedByFrame:(WKFrameInfo *)f
		 completionHandler:(void (^)(NSArray<NSURL *> *))done {
	done(nil);
}
- (void)webView:(WKWebView *)w
	requestMediaCapturePermissionForOrigin:(WKSecurityOrigin *)o
			      initiatedByFrame:(WKFrameInfo *)f
					  type:(WKMediaCaptureType)t
			       decisionHandler:(void (^)(WKPermissionDecision))decide {
	decide(WKPermissionDecisionDeny);
}

- (void)userContentController:(WKUserContentController *)c didReceiveScriptMessage:(WKScriptMessage *)m {
	// A flood ends the page from in here, and WebKit then lets go of this.
	__attribute__((objc_precise_lifetime)) FZUIWebGuard *me = self;
	if (!me.ident) return;
	NSString *s = [m.body isKindOfClass:NSString.class] ? m.body : nil;
	size_t n = [s lengthOfBytesUsingEncoding:NSUTF8StringEncoding];
	// Lone surrogates have no UTF-8: s.UTF8String is NULL and n is 0, and fazai.send makes none.
	if (!fz_ui_go_web_take(me.ident, n, s && m.frameInfo.mainFrame) || !me.ident) return;
	const char *text = s.UTF8String;
	if (text) fz_ui_go_web_message(me.ident, (char *)text, n);
}

- (void)webView:(WKWebView *)w startURLSchemeTask:(id<WKURLSchemeTask>)t {
	NSURLRequest *r = t.request;
	NSString *uri = r.URL.absoluteString, *method = r.HTTPMethod, *span = [r valueForHTTPHeaderField:@"Range"];
	if (!self.ident || !uri || !method) {
		[t didFailWithError:[NSError errorWithDomain:NSURLErrorDomain code:NSURLErrorResourceUnavailable userInfo:nil]];
		return;
	}
	uint64_t task = ++self.lastTask;
	self.tasks[@(task)] = t;
	fz_ui_go_web_request(self.ident, task, (char *)method.UTF8String, (char *)uri.UTF8String, (char *)(span.UTF8String ?: ""));
}
// After this any answer would be an exception.
- (void)webView:(WKWebView *)w stopURLSchemeTask:(id<WKURLSchemeTask>)t {
	for (NSNumber *k in self.tasks.allKeys) {
		if (self.tasks[k] != t) continue;
		[self.tasks removeObjectForKey:k];
		if (self.ident) fz_ui_go_web_dropped(self.ident, k.unsignedLongLongValue);
	}
}

// The list of a select is a menu, which lies over everything. fazai's own menus are FZUIMenu, and
// its windows have no others while a page is open.
- (void)menuBegan:(NSNotification *)n {
	NSMenu *m = n.object;
	if (![m isKindOfClass:NSMenu.class] || [m isKindOfClass:NSClassFromString(@"FZUIMenu")]) return;
	// The button that would paste for a page that may not.
	BOOL paste = [NSStringFromClass([(id)m.delegate class]) containsString:@"Paste"];
	self.menu = m;
	if (self.hold || paste) [self closeMenu];
}
- (void)closeMenu {
	NSMenu *m = self.menu;
	[m cancelTrackingWithoutAnimation];
	// Again from inside its loop: one that is only about to begin doesn't hear the first.
	[m performSelector:@selector(cancelTrackingWithoutAnimation)
		   withObject:nil
		   afterDelay:0
		      inModes:@[ NSEventTrackingRunLoopMode, NSRunLoopCommonModes ]];
}
@end

@interface FZUIWeb ()
@property(nonatomic) FZUIWebGuard *guard;
@property(nonatomic) NSMutableArray<NSTrackingArea *> *muted; // taken out for now, else nil
@property(nonatomic) BOOL kept;
@end

@implementation FZUIWeb
- (BOOL)acceptsFirstMouse:(NSEvent *)e {
	return YES;
}
- (BOOL)needsPanelToBecomeKey {
	return self.window.canBecomeKeyWindow;
}
- (void)willOpenMenu:(NSMenu *)menu withEvent:(NSEvent *)e {
	[menu removeAllItems];
}
// A tooltip is a window that could lie over the HUD with the page's words.
- (NSToolTipTag)addToolTipRect:(NSRect)r owner:(id)owner userData:(void *)data {
	return 0;
}
// The clipboard is kept until WebKit can't come back for anything of this page's.
- (void)dealloc {
	if (!self.kept) return;
	dispatch_async(dispatch_get_main_queue(), ^{
		fz_ui_clipboard_drop();
	});
}
// WebKit hears of the pointer through tracking areas, which needn't care that the window lets
// clicks through. They must come back as they were: WebKit compares them.
- (void)addTrackingArea:(NSTrackingArea *)a {
	if (self.muted)
		[self.muted addObject:a];
	else
		[super addTrackingArea:a];
}
- (void)removeTrackingArea:(NSTrackingArea *)a {
	if (self.muted && [self.muted indexOfObjectIdenticalTo:a] != NSNotFound)
		[self.muted removeObjectIdenticalTo:a];
	else
		[super removeTrackingArea:a];
}
- (void)mute:(BOOL)on {
	if (on == (self.muted != nil)) return;
	NSArray<NSTrackingArea *> *areas = on ? [self.trackingAreas copy] : self.muted;
	self.muted = nil;
	if (!on) {
		for (NSTrackingArea *a in areas) [super addTrackingArea:a];
		return;
	}
	for (NSTrackingArea *a in areas) [super removeTrackingArea:a];
	self.muted = [areas mutableCopy];
	// A last move to a place outside of the page, so that nothing in it stays lit.
	NSEvent *e = [NSEvent mouseEventWithType:NSEventTypeMouseMoved
					location:NSMakePoint(-10, -10)
				   modifierFlags:0
				       timestamp:NSProcessInfo.processInfo.systemUptime
				    windowNumber:self.window.windowNumber
					 context:nil
				     eventNumber:0
				      clickCount:0
					pressure:0];
	for (NSTrackingArea *a in areas) {
		if (!(a.options & NSTrackingMouseMoved) || ![a.owner respondsToSelector:@selector(mouseMoved:)]) continue;
		[(NSResponder *)a.owner mouseMoved:e];
		break;
	}
}
// Look Up opens a window with what it found on the network.
- (void)quickLookWithEvent:(NSEvent *)e {
}
@end

static FZUIWeb *fz_ui_web_of(void *web) { return (__bridge FZUIWeb *)web; }

static NSArray<NSString *> *fz_ui_lines(const char *s) {
	return [@(s ?: "") componentsSeparatedByString:@"\n"];
}

// Turns features off, and makes sure of it.
static NSString *fz_ui_web_off(WKPreferences *p, NSSet<NSString *> *off, NSSet<NSString *> *must) {
	NSMutableSet *left = [must mutableCopy];
	for (NSObject *f in [WKPreferences _features]) {
		NSString *key = [f key];
		if (![off containsObject:key]) continue;
		[p _setEnabled:NO forFeature:f];
		if ([p _isEnabledForFeature:f]) return [NSString stringWithFormat:@"%@ stays on", key];
		[left removeObject:key];
	}
	return left.count ? [NSString stringWithFormat:@"WebKit has no %@", left.anyObject] : nil;
}

char *fz_ui_web_new(uint64_t id, void *view, const fz_ui_web_settings *s, void **web) {
	FZ_UI_TRY
		FZ_UI_MAIN
		char *missing = fz_ui_web_missing();
		if (missing) return missing;
		if (!fz_ui_rules) return fz_ui_error(@"there is no block list");
		NSString *script = @(s->script), *policy = @(s->policy), *scheme = @(s->scheme);
		if (!script || !policy || !scheme) return fz_ui_error(@"a setting is not UTF-8");

		WKWebViewConfiguration *c = [WKWebViewConfiguration new];
		// Nothing on disk. Should anything ever ask for the network, it is sent to a port nobody
		// can listen on.
		WKWebsiteDataStore *store = WKWebsiteDataStore.nonPersistentDataStore;
		nw_proxy_config_t proxy = nw_proxy_config_create_http_connect(nw_endpoint_create_host("127.0.0.1", "1"), NULL);
		if (!store || !proxy) return fz_ui_error(@"no closed network");
		nw_proxy_config_set_failover_allowed(proxy, false);
		store.proxyConfigurations = @[ proxy ];
		c.websiteDataStore = store;
		[c _setAllowedNetworkHosts:[NSSet set]];
		[c _setOverrideContentSecurityPolicy:policy];
		if ([c respondsToSelector:@selector(_setMediaCaptureEnabled:)]) [c _setMediaCaptureEnabled:NO];
		if ([c respondsToSelector:@selector(_setAllowsMetaRefresh:)]) [c _setAllowsMetaRefresh:NO];
		if ([c respondsToSelector:@selector(_setServiceControlsEnabled:)]) [c _setServiceControlsEnabled:NO];
		// The ground of the view shows through until the page paints its own.
		if ([c respondsToSelector:@selector(_setDrawsBackground:)]) [c _setDrawsBackground:NO];
		c.allowsAirPlayForMediaPlayback = NO;
		c.upgradeKnownHostsToHTTPS = NO;
		c.allowsInlinePredictions = NO;
		c.mediaTypesRequiringUserActionForPlayback = WKAudiovisualMediaTypeNone;
		// WebKit's header has it only for apps that need macOS 15 or later. -1 is NSWritingToolsBehaviorNone.
		if ([c respondsToSelector:@selector(setWritingToolsBehavior:)]) [c setWritingToolsBehavior:-1];

		WKPreferences *p = c.preferences;
		p.fraudulentWebsiteWarningEnabled = NO; // it would ask a server about addresses
		p.javaScriptCanOpenWindowsAutomatically = NO;
		p.elementFullscreenEnabled = NO;
		NSString *open = fz_ui_web_off(p, [NSSet setWithArray:fz_ui_lines(s->off)], [NSSet setWithArray:fz_ui_lines(s->must)]);
		if (open) return fz_ui_error(open);

		FZUIWebGuard *g = [FZUIWebGuard new];
		g.tasks = [NSMutableDictionary dictionary];
		[c setURLSchemeHandler:g forURLScheme:scheme];
		WKUserContentController *u = c.userContentController;
		[u addContentRuleList:fz_ui_rules];
		[u addScriptMessageHandler:g contentWorld:WKContentWorld.pageWorld name:@"fazai"];
		[u addUserScript:[[WKUserScript alloc] initWithSource:script
							injectionTime:WKUserScriptInjectionTimeAtDocumentStart
						     forMainFrameOnly:NO
						       inContentWorld:WKContentWorld.pageWorld]];

		if (!fz_ui_clipboard_keep()) return fz_ui_error(@"the clipboard can't be kept from it");
		FZUIWeb *w = nil;
		@try {
			w = [[FZUIWeb alloc] initWithFrame:NSZeroRect configuration:c];
		} @finally {
			if (!w) fz_ui_clipboard_drop();
		}
		if (!w) return fz_ui_error(@"no web view");
		w.kept = YES;
		w.guard = g;
		g.web = w;
		g.ident = id;
		w.navigationDelegate = g;
		w.UIDelegate = g;
		w.inspectable = NO;
		w.allowsLinkPreview = NO;
		w.allowsMagnification = NO;
		w.allowsBackForwardNavigationGestures = NO;
		w.hidden = YES;
		[NSNotificationCenter.defaultCenter addObserver:g
						       selector:@selector(menuBegan:)
							   name:NSMenuDidBeginTrackingNotification
							 object:nil];
		[(__bridge FZUIView *)view host:w radius:s->radius];
		*web = (void *)CFBridgingRetain(w);
	FZ_UI_CATCH
}

char *fz_ui_web_load(void *web, const char *uri) {
	FZ_UI_TRY
		FZ_UI_MAIN
		NSURL *u = [NSURL URLWithString:@(uri)];
		if (!u) return fz_ui_error(@"not an address");
		[fz_ui_web_of(web) loadRequest:[NSURLRequest requestWithURL:u]];
	FZ_UI_CATCH
}

static void fz_ui_web_run_in(FZUIWeb *w, NSString *body, NSDictionary *args, WKContentWorld *world) {
	uint64_t ident = w.guard.ident;
	[w callAsyncJavaScript:body
			arguments:args
			  inFrame:nil
		   inContentWorld:world
		completionHandler:^(id result, NSError *err) {
			if (ident) fz_ui_go_web_called(ident);
		}];
}

char *fz_ui_web_receive(void *web, const char *json) {
	FZ_UI_TRY
		FZ_UI_MAIN
		NSString *data = @(json);
		if (!data) return fz_ui_error(@"a message is not UTF-8");
		// As an argument, never as part of the text.
		fz_ui_web_run_in(fz_ui_web_of(web), @"__fazaiReceive(data)", @{@"data" : data}, WKContentWorld.pageWorld);
	FZ_UI_CATCH
}

char *fz_ui_web_ping(void *web) {
	FZ_UI_TRY
		FZ_UI_MAIN
		// In a world of its own: the page can neither see it nor answer in its place.
		fz_ui_web_run_in(fz_ui_web_of(web), @"return 0", @{}, [WKContentWorld worldWithName:@"fazai"]);
	FZ_UI_CATCH
}

char *fz_ui_web_place(void *web, double x, double y, double w, double h) {
	FZ_UI_TRY
		FZ_UI_MAIN
		fz_ui_web_of(web).frame = NSMakeRect(x, y, w, h);
	FZ_UI_CATCH
}

void fz_ui_web_show(void *web, int on) {
	@autoreleasepool { @try {
		FZUIWeb *w = fz_ui_web_of(web);
		FZUIView *v = (FZUIView *)w.window;
		w.hidden = !on;
		// AppKit takes the keyboard from a view that is hidden, and gives it back to none.
		if (on && v.leader == w) [v lead:w];
		if (!on) fz_ui_web_menus(web, -1);
	FZ_UI_QUIET
}

void fz_ui_web_focus(void *web, int on) {
	@autoreleasepool { @try {
		FZUIWeb *w = fz_ui_web_of(web);
		[(FZUIView *)w.window lead:on ? w : nil];
	FZ_UI_QUIET
}

// hold is 1 or 0, or -1 to close what is open and change nothing else.
void fz_ui_web_menus(void *web, int hold) {
	@autoreleasepool { @try {
		FZUIWeb *w = fz_ui_web_of(web);
		FZUIView *v = (FZUIView *)w.window;
		if (hold >= 0) w.guard.hold = v.childless = hold != 0;
		if (hold == 0) return;
		[w.guard closeMenu];
		for (NSWindow *c in [v.childWindows copy]) {
			[v removeChildWindow:c];
			[c orderOut:nil];
		}
	FZ_UI_QUIET
}

void fz_ui_web_mute(void *web, int on) {
	@autoreleasepool { @try {
		[fz_ui_web_of(web) mute:on != 0];
	FZ_UI_QUIET
}

char *fz_ui_web_memory(void *web, int64_t *bytes) {
	FZ_UI_TRY
		FZ_UI_MAIN
		FZUIWeb *w = fz_ui_web_of(web);
		// Canvases and video live in the GPU process, which fazai's pages share.
		pid_t pids[] = {w._webProcessIdentifier, w._gpuProcessIdentifier};
		*bytes = 0;
		for (int i = 0; i < 2; i++) {
			struct rusage_info_v4 use;
			if (pids[i] <= 0) continue;
			if (proc_pid_rusage(pids[i], RUSAGE_INFO_V4, (rusage_info_t *)&use) != 0)
				return fz_ui_error([NSString stringWithFormat:@"process %d: %s", pids[i], strerror(errno)]);
			*bytes += (int64_t)use.ri_phys_footprint;
		}
	FZ_UI_CATCH
}

void fz_ui_web_free(void *web) {
	@autoreleasepool { @try {
		FZUIWeb *w = CFBridgingRelease(web);
		FZUIWebGuard *g = w.guard;
		fz_ui_web_menus(web, -1);
		g.ident = 0;
		[NSNotificationCenter.defaultCenter removeObserver:g];
		w.navigationDelegate = nil;
		w.UIDelegate = nil;
		[(FZUIView *)w.window unhost:w];
		[w stopLoading];
		[g.tasks removeAllObjects];
		[w.configuration.userContentController removeAllScriptMessageHandlers];
		[w.configuration.userContentController removeAllUserScripts];
		if (w._webProcessIdentifier > 0) [w _killWebContentProcessAndResetState];
	FZ_UI_QUIET
}

// ---- Answers ----

static id<WKURLSchemeTask> fz_ui_web_task(void *web, uint64_t task) { return fz_ui_web_of(web).guard.tasks[@(task)]; }

int fz_ui_web_respond(void *web, uint64_t task, int status, const char *headers) {
	int ok = 0;
	@autoreleasepool { @try {
		id<WKURLSchemeTask> t = fz_ui_web_task(web, task);
		NSArray<NSString *> *lines = fz_ui_lines(headers);
		NSMutableDictionary *h = [NSMutableDictionary dictionary];
		for (NSUInteger i = 0; i + 1 < lines.count; i += 2) h[lines[i]] = lines[i + 1];
		NSURL *u = t.request.URL;
		NSHTTPURLResponse *r = u ? [[NSHTTPURLResponse alloc] initWithURL:u statusCode:status HTTPVersion:@"HTTP/1.1" headerFields:h] : nil;
		if (r) {
			[t didReceiveResponse:r];
			ok = 1;
		}
	FZ_UI_QUIET
	return ok;
}

int fz_ui_web_data(void *web, uint64_t task, const void *bytes, size_t n) {
	int ok = 0;
	@autoreleasepool { @try {
		id<WKURLSchemeTask> t = fz_ui_web_task(web, task);
		if (t) {
			[t didReceiveData:[NSData dataWithBytes:bytes length:n]];
			ok = 1;
		}
	FZ_UI_QUIET
	return ok;
}

// The task leaves the list first: an answer may have WebKit call back.
static id<WKURLSchemeTask> fz_ui_web_last(void *web, uint64_t task) {
	id<WKURLSchemeTask> t = fz_ui_web_task(web, task);
	[fz_ui_web_of(web).guard.tasks removeObjectForKey:@(task)];
	return t;
}

void fz_ui_web_finish(void *web, uint64_t task) {
	@autoreleasepool { @try {
		[fz_ui_web_last(web, task) didFinish];
	FZ_UI_QUIET
}

void fz_ui_web_refuse(void *web, uint64_t task) {
	@autoreleasepool { @try {
		[fz_ui_web_last(web, task)
			didFailWithError:[NSError errorWithDomain:NSURLErrorDomain code:NSURLErrorFileDoesNotExist userInfo:nil]];
	FZ_UI_QUIET
}

// ---- For tests ----

void fz_ui_web_pids(void *web, int *page, int *gpu) {
	@autoreleasepool { @try {
		*page = fz_ui_web_of(web)._webProcessIdentifier;
		*gpu = fz_ui_web_of(web)._gpuProcessIdentifier;
	FZ_UI_QUIET
}

void fz_ui_web_run(double seconds) {
	@autoreleasepool { @try {
		[NSRunLoop.currentRunLoop runMode:NSDefaultRunLoopMode beforeDate:[NSDate dateWithTimeIntervalSinceNow:seconds]];
	FZ_UI_QUIET
}

void fz_ui_web_click(void *web, double x, double y) {
	@autoreleasepool { @try {
		FZUIWeb *w = fz_ui_web_of(web);
		NSPoint at = [w convertPoint:NSMakePoint(x, y) toView:nil];
		for (NSNumber *type in @[ @(NSEventTypeLeftMouseDown), @(NSEventTypeLeftMouseUp) ])
			[w.window sendEvent:[NSEvent mouseEventWithType:type.unsignedIntegerValue
							       location:at
							  modifierFlags:0
							      timestamp:NSProcessInfo.processInfo.systemUptime
							   windowNumber:w.window.windowNumber
								context:nil
							    eventNumber:0
							     clickCount:1
							       pressure:1]];
	FZ_UI_QUIET
}

void fz_ui_web_press(void *web, const char *key, int code) {
	@autoreleasepool { @try {
		FZUIWeb *w = fz_ui_web_of(web);
		[w.window performKeyEquivalent:[NSEvent keyEventWithType:NSEventTypeKeyDown
								location:NSZeroPoint
							   modifierFlags:NSEventModifierFlagCommand
							       timestamp:NSProcessInfo.processInfo.systemUptime
							    windowNumber:w.window.windowNumber
								 context:nil
							      characters:@(key)
					     charactersIgnoringModifiers:@(key)
							       isARepeat:NO
								 keyCode:(unsigned short)code]];
	FZ_UI_QUIET
}

int fz_ui_web_areas(void *web) { return (int)fz_ui_web_of(web).trackingAreas.count; }

int fz_ui_web_copy(const char *utf8) {
	@autoreleasepool {
		NSPasteboard *board = NSPasteboard.generalPasteboard;
		[board clearContents];
		return [board setString:@(utf8) forType:NSPasteboardTypeString];
	}
}
