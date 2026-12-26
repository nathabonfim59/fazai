//go:build linux

#define _GNU_SOURCE // dladdr, RTLD_NEXT
#include "bridge.h"
#include "_cgo_export.h"

#include <dlfcn.h>
#include <gio/gunixinputstream.h>
#include <signal.h>
#include <string.h>

// name, result, arguments
#define CALLS(X) \
	X(webkit_web_view_get_type, GType, (void)) \
	X(webkit_web_context_get_type, GType, (void)) \
	X(webkit_settings_new, void *, (void)) \
	X(webkit_settings_get_all_features, void *, (void)) \
	X(webkit_settings_set_feature_enabled, void, (void *, void *, gboolean)) \
	X(webkit_feature_list_get_length, gsize, (void *)) \
	X(webkit_feature_list_get, void *, (void *, gsize)) \
	X(webkit_feature_list_unref, void, (void *)) \
	X(webkit_feature_get_identifier, const char *, (void *)) \
	X(webkit_network_session_new_ephemeral, void *, (void)) \
	X(webkit_network_session_set_proxy_settings, void, (void *, int, void *)) \
	X(webkit_network_proxy_settings_new, void *, (const char *, const char *const *)) \
	X(webkit_network_proxy_settings_free, void, (void *)) \
	X(webkit_memory_pressure_settings_new, void *, (void)) \
	X(webkit_memory_pressure_settings_set_memory_limit, void, (void *, guint)) \
	X(webkit_memory_pressure_settings_set_kill_threshold, void, (void *, double)) \
	X(webkit_memory_pressure_settings_free, void, (void *)) \
	X(webkit_web_context_register_uri_scheme, void, (void *, const char *, void (*)(void *, gpointer), gpointer, GDestroyNotify)) \
	X(webkit_web_context_get_security_manager, void *, (void *)) \
	X(webkit_web_context_set_cache_model, void, (void *, int)) \
	X(webkit_security_manager_register_uri_scheme_as_secure, void, (void *, const char *)) \
	X(webkit_user_content_manager_new, void *, (void)) \
	X(webkit_user_content_manager_add_script, void, (void *, void *)) \
	X(webkit_user_content_manager_add_style_sheet, void, (void *, void *)) \
	X(webkit_user_content_manager_register_script_message_handler, gboolean, (void *, const char *, const char *)) \
	X(webkit_user_script_new, void *, (const char *, int, int, const char *const *, const char *const *)) \
	X(webkit_user_script_unref, void, (void *)) \
	X(webkit_user_style_sheet_new, void *, (const char *, int, int, const char *const *, const char *const *)) \
	X(webkit_user_style_sheet_unref, void, (void *)) \
	X(webkit_web_view_load_uri, void, (void *, const char *)) \
	X(webkit_web_view_set_background_color, void, (void *, const GdkRGBA *)) \
	X(webkit_web_view_terminate_web_process, void, (void *)) \
	X(webkit_web_view_get_is_web_process_responsive, gboolean, (void *)) \
	X(webkit_web_view_call_async_javascript_function, void, (void *, const char *, gssize, GVariant *, const char *, const char *, GCancellable *, GAsyncReadyCallback, gpointer)) \
	X(webkit_web_view_call_async_javascript_function_finish, void *, (void *, GAsyncResult *, GError **)) \
	X(webkit_policy_decision_use, void, (void *)) \
	X(webkit_policy_decision_ignore, void, (void *)) \
	X(webkit_navigation_policy_decision_get_navigation_action, void *, (void *)) \
	X(webkit_navigation_action_get_request, void *, (void *)) \
	X(webkit_response_policy_decision_get_request, void *, (void *)) \
	X(webkit_response_policy_decision_is_mime_type_supported, gboolean, (void *)) \
	X(webkit_uri_request_get_uri, const char *, (void *)) \
	X(webkit_permission_request_deny, void, (void *)) \
	X(webkit_permission_state_query_finish, void, (void *, int)) \
	X(webkit_script_dialog_close, void, (void *)) \
	X(webkit_file_chooser_request_cancel, void, (void *)) \
	X(webkit_color_chooser_request_cancel, void, (void *)) \
	X(webkit_authentication_request_cancel, void, (void *)) \
	X(webkit_option_menu_close, void, (void *)) \
	X(webkit_download_cancel, void, (void *)) \
	X(webkit_uri_scheme_request_get_path, const char *, (void *)) \
	X(webkit_uri_scheme_request_get_http_method, const char *, (void *)) \
	X(webkit_uri_scheme_request_finish, void, (void *, GInputStream *, gint64, const char *)) \
	X(webkit_uri_scheme_request_finish_error, void, (void *, GError *)) \
	X(jsc_value_is_string, gboolean, (void *)) \
	X(jsc_value_to_string_as_bytes, GBytes *, (void *))

#define DECLARE(name, result, args) static result(*p_##name) args;
CALLS(DECLARE)

// ---- The clipboard ----

// WebKit lets any script write to the clipboard during a click, and copies whatever a script
// selects to the one of the middle button. No setting of WebKit's stops that, and a script can't:
// each empty frame brings functions of its own. But the page's process has no clipboard. WebKit
// sets it here, in fazai's, with GDK's function, and the linker gives it this one instead, since
// the program comes before its libraries.

static gint64 copy_until; // the user pressed the keys for copying: one write may pass before then

// is_webkit reports whether code belongs to WebKit's library.
static gboolean is_webkit(void *code) {
	Dl_info lib, caller;
	return p_webkit_web_view_get_type && dladdr((void *)p_webkit_web_view_get_type, &lib) && dladdr(code, &caller) &&
		lib.dli_fbase == caller.dli_fbase;
}

gboolean gdk_clipboard_set_content(GdkClipboard *clipboard, GdkContentProvider *content) {
	static gboolean (*real)(GdkClipboard *, GdkContentProvider *);
	if (!real) {
		real = (gboolean(*)(GdkClipboard *, GdkContentProvider *))dlsym(RTLD_NEXT, "gdk_clipboard_set_content");
	}
	if (is_webkit(__builtin_return_address(0))) {
		GdkDisplay *d = gdk_clipboard_get_display(clipboard);
		if (!content || clipboard != gdk_display_get_clipboard(d) || g_get_monotonic_time() > copy_until) {
			return FALSE;
		}
		copy_until = 0;
	}
	return real ? real(clipboard, content) : FALSE;
}

// holds_clipboard makes sure that a library opened now finds the function above first.
static gboolean holds_clipboard(void) {
	return dlsym(RTLD_DEFAULT, "gdk_clipboard_set_content") == (void *)gdk_clipboard_set_content &&
		dlsym(RTLD_NEXT, "gdk_clipboard_set_content") != NULL;
}

static gboolean on_key(GtkEventControllerKey *keys, guint key, guint code, GdkModifierType held, gpointer data) {
	gboolean ctrl = (held & GDK_CONTROL_MASK) != 0, shift = (held & GDK_SHIFT_MASK) != 0;
	guint k = gdk_keyval_to_lower(key);
	if ((ctrl && (k == GDK_KEY_c || k == GDK_KEY_x || k == GDK_KEY_Insert || k == GDK_KEY_KP_Insert)) ||
		(shift && (k == GDK_KEY_Delete || k == GDK_KEY_KP_Delete)) || k == GDK_KEY_Copy || k == GDK_KEY_Cut) {
		copy_until = g_get_monotonic_time() + G_USEC_PER_SEC;
	}
	return FALSE;
}

const char *fz_wv_open(void) {
	static gsize once;
	static const char *failed;
	if (g_once_init_enter(&once)) {
		void *lib = dlopen("libwebkitgtk-6.0.so.4", RTLD_LAZY | RTLD_LOCAL);
		if (!lib) {
			failed = g_strdup(dlerror());
		}
#define FIND(name, result, args) \
	if (!failed && !(p_##name = (result(*) args)dlsym(lib, #name))) { \
		failed = "it has no " #name; \
	}
		CALLS(FIND)
		if (!failed && !holds_clipboard()) {
			failed = "the clipboard can't be kept from it";
		}
		g_once_init_leave(&once, 1);
	}
	return failed;
}

void fz_wv_signals(void) {
	for (int s = 1; s < NSIG; s++) {
		struct sigaction a;
		if (sigaction(s, NULL, &a) != 0 || (a.sa_flags & SA_ONSTACK)) {
			continue;
		}
		if (a.sa_handler == SIG_DFL || a.sa_handler == SIG_IGN) {
			continue;
		}
		a.sa_flags |= SA_ONSTACK;
		sigaction(s, &a, NULL);
	}
}

// ---- What a page asks for, and doesn't get ----

static uint64_t id_of(gpointer data) { return ((fz_wv *)data)->id; }

static gboolean on_policy(void *view, void *decision, int type, gpointer data) {
	const char *uri = NULL;
	gboolean ok = FALSE;
	if (type == 0) { // a navigation, by the page or by us
		uri = p_webkit_uri_request_get_uri(p_webkit_navigation_action_get_request(p_webkit_navigation_policy_decision_get_navigation_action(decision)));
		ok = fazaiWebviewNavigate(id_of(data), (char *)uri);
	} else if (type == 2) { // an answer; one WebKit can't show would become a download
		uri = p_webkit_uri_request_get_uri(p_webkit_response_policy_decision_get_request(decision));
		ok = p_webkit_response_policy_decision_is_mime_type_supported(decision) && fazaiWebviewOwn((char *)uri);
	}
	if (ok) {
		p_webkit_policy_decision_use(decision);
	} else {
		p_webkit_policy_decision_ignore(decision);
	}
	return TRUE;
}

static GtkWidget *on_create(void *view, void *action, gpointer data) { return NULL; }

static gboolean on_permission(void *view, void *request, gpointer data) {
	p_webkit_permission_request_deny(request);
	return TRUE;
}

static gboolean on_permission_state(void *view, void *query, gpointer data) {
	p_webkit_permission_state_query_finish(query, 1); // WEBKIT_PERMISSION_STATE_DENIED
	return TRUE;
}

static gboolean on_dialog(void *view, void *dialog, gpointer data) {
	p_webkit_script_dialog_close(dialog);
	return TRUE;
}

static gboolean on_files(void *view, void *request, gpointer data) {
	p_webkit_file_chooser_request_cancel(request);
	return TRUE;
}

static gboolean on_color(void *view, void *request, gpointer data) {
	p_webkit_color_chooser_request_cancel(request);
	return TRUE;
}

static gboolean on_authenticate(void *view, void *request, gpointer data) {
	p_webkit_authentication_request_cancel(request);
	return TRUE;
}

static gboolean on_refused(void *view, void *what, gpointer data) { return TRUE; }
static gboolean on_context_menu(void *view, void *menu, void *hit, gpointer data) { return TRUE; }
static gboolean on_fullscreen(void *view, gpointer data) { return TRUE; }

static void on_download(void *session, void *download, gpointer data) { p_webkit_download_cancel(download); }

static void menu_gone(gpointer data, GObject *was) {
	fz_wv *w = data;
	if (w->menu == was) {
		w->menu = NULL;
	}
}

static gboolean on_menu(void *view, void *menu, GdkRectangle *at, gpointer data) {
	fz_wv *w = data;
	if (w->menus_off) {
		p_webkit_option_menu_close(menu);
		return TRUE;
	}
	if (w->menu) {
		g_object_weak_unref(w->menu, menu_gone, w);
	}
	w->menu = menu;
	g_object_weak_ref(menu, menu_gone, w);
	return FALSE;
}

// A tooltip is a window of its own, so it could lie over the HUD with the page's words.
static void on_tooltip(GtkWidget *view, GParamSpec *spec, gpointer data) {
	if (gtk_widget_get_has_tooltip(view)) {
		gtk_widget_set_has_tooltip(view, FALSE);
	}
}

// ---- What a page is ----

static void on_request(void *request, gpointer data) {
	g_object_ref(request);
	fazaiWebviewRequest(id_of(data), request, (char *)p_webkit_uri_scheme_request_get_path(request),
		(char *)p_webkit_uri_scheme_request_get_http_method(request));
}

void fz_wv_answer(void *request, GInputStream *in, int64_t size, const char *type) {
	p_webkit_uri_scheme_request_finish(request, in, size, type);
	g_object_unref(in);
	g_object_unref(request);
}

void fz_wv_answer_fd(void *request, int fd, int64_t size, const char *type) {
	fz_wv_answer(request, g_unix_input_stream_new(fd, TRUE), size, type);
}

void fz_wv_refuse(void *request) {
	GError *err = g_error_new_literal(G_IO_ERROR, G_IO_ERROR_NOT_FOUND, "not found");
	p_webkit_uri_scheme_request_finish_error(request, err);
	g_error_free(err);
	g_object_unref(request);
}

static void on_message(void *content, void *value, gpointer data) {
	fz_wv_signals(); // the first message starts a script engine in this process
	if (!p_jsc_value_is_string(value)) {
		fazaiWebviewMessage(id_of(data), NULL, 0);
		return;
	}
	GBytes *b = p_jsc_value_to_string_as_bytes(value);
	gsize n = 0;
	const void *s = g_bytes_get_data(b, &n);
	fazaiWebviewMessage(id_of(data), (char *)s, n);
	g_bytes_unref(b);
}

static void on_load(void *view, int event, gpointer data) { fazaiWebviewLoad(id_of(data), event); }

static gboolean on_load_failed(void *view, int event, const char *uri, GError *err, gpointer data) {
	fazaiWebviewLoadFailed(id_of(data), event, (char *)uri, err ? err->message : "");
	return TRUE; // no error page of WebKit's
}

static void on_gone(void *view, int reason, gpointer data) { fazaiWebviewGone(id_of(data), reason); }

static void on_responsive(void *view, GParamSpec *spec, gpointer data) {
	fazaiWebviewAnswers(id_of(data), p_webkit_web_view_get_is_web_process_responsive(view));
}

// set gives settings a property when this version of WebKit has it.
static void set(void *settings, const char *name, gboolean on) {
	GParamSpec *p = g_object_class_find_property(G_OBJECT_GET_CLASS(settings), name);
	if (p && p->value_type == G_TYPE_BOOLEAN && !(p->flags & G_PARAM_DEPRECATED)) {
		g_object_set(settings, name, on, NULL);
	}
}

static void *settings(void) {
	void *s = p_webkit_settings_new();
	static const char *off[] = {
		"enable-webrtc", "enable-media-stream", "enable-encrypted-media", "enable-mock-capture-devices",
		"enable-developer-extras", "enable-write-console-messages-to-stdout", "enable-fullscreen",
		"enable-back-forward-navigation-gestures", "enable-page-cache", "enable-site-specific-quirks",
		"enable-hyperlink-auditing", "enable-dns-prefetching", "allow-modal-dialogs",
		"javascript-can-access-clipboard", "javascript-can-open-windows-automatically",
		"allow-file-access-from-file-urls", "allow-universal-access-from-file-urls",
		"allow-top-navigation-to-data-urls", "disable-web-security",
	};
	for (gsize i = 0; i < G_N_ELEMENTS(off); i++) {
		set(s, off[i], FALSE);
	}
	// The policy and the settings above close these doors already; this takes the doors out.
	static const char *gone[] = {
		"AsyncClipboardAPI", "BeaconAPI", "GeolocationAPI", "LinkPreconnect", "LinkPreconnectEarlyHints", "LinkPrefetch",
		"Notifications", "NotificationEvent", "PeerConnection", "PushAPI", "ServiceWorkers", "SharedWorker",
		"SpeculationRulesPrefetch", "SpeechRecognition", "StorageAccessAPI", "WebShare", "WebSocket", "WebTransport",
		"DownloadAttribute", "MediaDevices",
	};
	void *all = p_webkit_settings_get_all_features();
	for (gsize i = 0; i < p_webkit_feature_list_get_length(all); i++) {
		void *f = p_webkit_feature_list_get(all, i);
		const char *name = p_webkit_feature_get_identifier(f);
		for (gsize j = 0; j < G_N_ELEMENTS(gone); j++) {
			if (strcmp(name, gone[j]) == 0) {
				p_webkit_settings_set_feature_enabled(s, f, FALSE);
			}
		}
	}
	p_webkit_feature_list_unref(all);
	return s;
}

// fix_dpi says out loud the 96 GTK means when the desktop sets no DPI. WebKit works one out from
// the monitor's size in millimetres instead, and monitors that report none, as those of virtual
// machines and some projectors, give it a zoom that is not a number and pages of no size.
static void fix_dpi(void) {
	GtkSettings *s = gtk_settings_get_default();
	int dpi = 0;
	g_object_get(s, "gtk-xft-dpi", &dpi, NULL);
	if (dpi <= 0) {
		g_object_set(s, "gtk-xft-dpi", 96 * 1024, NULL);
	}
}

fz_wv *fz_wv_new(uint64_t id, const char *scheme, const char *csp, const char *script, const char *style, const GdkRGBA *ground) {
	fix_dpi();
	fz_wv *w = g_new0(fz_wv, 1);
	w->id = id;

	void *pressure = p_webkit_memory_pressure_settings_new();
	p_webkit_memory_pressure_settings_set_memory_limit(pressure, 1536); // MB
	p_webkit_memory_pressure_settings_set_kill_threshold(pressure, 1.0);
	void *context = g_object_new(p_webkit_web_context_get_type(), "memory-pressure-settings", pressure, NULL);
	p_webkit_memory_pressure_settings_free(pressure);
	p_webkit_web_context_set_cache_model(context, 0); // keep nothing
	p_webkit_web_context_register_uri_scheme(context, scheme, on_request, w, NULL);
	p_webkit_security_manager_register_uri_scheme_as_secure(p_webkit_web_context_get_security_manager(context), scheme);

	void *session = p_webkit_network_session_new_ephemeral();
	// Should anything ever ask for the network, it is sent to a port nobody can listen on.
	void *proxy = p_webkit_network_proxy_settings_new("http://127.0.0.1:1", NULL);
	p_webkit_network_session_set_proxy_settings(session, 2, proxy);
	p_webkit_network_proxy_settings_free(proxy);
	g_signal_connect(session, "download-started", G_CALLBACK(on_download), NULL);

	void *content = p_webkit_user_content_manager_new();
	w->content = content;
	void *u = p_webkit_user_script_new(script, 1, 0, NULL, NULL); // the top frame, at its start
	p_webkit_user_content_manager_add_script(content, u);
	p_webkit_user_script_unref(u);
	u = p_webkit_user_style_sheet_new(style, 1, 0, NULL, NULL); // as the user's: the page may override
	p_webkit_user_content_manager_add_style_sheet(content, u);
	p_webkit_user_style_sheet_unref(u);
	g_signal_connect(content, "script-message-received::fazai", G_CALLBACK(on_message), w);
	p_webkit_user_content_manager_register_script_message_handler(content, "fazai", NULL);

	void *s = settings();
	w->view = g_object_new(p_webkit_web_view_get_type(), "web-context", context, "network-session", session, "settings", s,
		"user-content-manager", content, "default-content-security-policy", csp, NULL);
	g_object_ref_sink(w->view);
	g_object_unref(s);
	g_object_unref(session);
	g_object_unref(context);
	p_webkit_web_view_set_background_color(w->view, ground);

	struct {
		const char *name;
		GCallback fn;
	} on[] = {
		{"decide-policy", G_CALLBACK(on_policy)},
		{"create", G_CALLBACK(on_create)},
		{"permission-request", G_CALLBACK(on_permission)},
		{"query-permission-state", G_CALLBACK(on_permission_state)},
		{"script-dialog", G_CALLBACK(on_dialog)},
		{"run-file-chooser", G_CALLBACK(on_files)},
		{"run-color-chooser", G_CALLBACK(on_color)},
		{"authenticate", G_CALLBACK(on_authenticate)},
		{"show-notification", G_CALLBACK(on_refused)},
		{"print", G_CALLBACK(on_refused)},
		{"context-menu", G_CALLBACK(on_context_menu)},
		{"enter-fullscreen", G_CALLBACK(on_fullscreen)},
		{"show-option-menu", G_CALLBACK(on_menu)},
		{"load-changed", G_CALLBACK(on_load)},
		{"load-failed", G_CALLBACK(on_load_failed)},
		{"web-process-terminated", G_CALLBACK(on_gone)},
		{"notify::is-web-process-responsive", G_CALLBACK(on_responsive)},
		{"notify::has-tooltip", G_CALLBACK(on_tooltip)},
	};
	for (gsize i = 0; i < G_N_ELEMENTS(on); i++) {
		g_signal_connect(w->view, on[i].name, on[i].fn, w);
	}
	GtkEventController *keys = gtk_event_controller_key_new();
	gtk_event_controller_set_propagation_phase(keys, GTK_PHASE_CAPTURE); // before WebKit has it
	g_signal_connect(keys, "key-pressed", G_CALLBACK(on_key), NULL);
	gtk_widget_add_controller(w->view, keys);
	fz_wv_signals();
	return w;
}

// fz_wv_free ends the page's process, hung or not, and lets go of the widget, which its parent
// must have dropped. w itself stays: WebKit may still hold the request callback's pointer.
void fz_wv_free(fz_wv *w) {
	fz_wv_menus(w, TRUE);
	if (w->menu) {
		g_object_weak_unref(w->menu, menu_gone, w);
		w->menu = NULL;
	}
	g_signal_handlers_disconnect_by_data(w->view, w);
	g_signal_handlers_disconnect_by_data(w->content, w);
	p_webkit_web_view_terminate_web_process(w->view);
	g_object_unref(w->content);
	g_object_unref(w->view);
	w->view = NULL;
	w->content = NULL;
}

void fz_wv_load(fz_wv *w, const char *uri) { p_webkit_web_view_load_uri(w->view, uri); }

void fz_wv_ground(fz_wv *w, const GdkRGBA *ground) { p_webkit_web_view_set_background_color(w->view, ground); }

void fz_wv_kill(fz_wv *w) { p_webkit_web_view_terminate_web_process(w->view); }

static void called(GObject *view, GAsyncResult *r, gpointer id) {
	void *v = p_webkit_web_view_call_async_javascript_function_finish(view, r, NULL);
	if (v) {
		g_object_unref(v);
	}
	fz_wv_signals();
	fazaiWebviewCalled((uint64_t)(uintptr_t)id);
}

void fz_wv_call(fz_wv *w, const char *body, const char *data) {
	GVariantBuilder b;
	g_variant_builder_init(&b, G_VARIANT_TYPE_VARDICT);
	g_variant_builder_add(&b, "{sv}", "data", g_variant_new_string(data));
	p_webkit_web_view_call_async_javascript_function(w->view, body, -1, g_variant_builder_end(&b), NULL, NULL, NULL, called,
		(gpointer)(uintptr_t)w->id);
}

// fz_wv_menus closes what a page has open outside its own surface and, while off, keeps it closed.
void fz_wv_menus(fz_wv *w, gboolean off) {
	w->menus_off = off;
	if (!off) {
		return;
	}
	if (w->menu) {
		p_webkit_option_menu_close(w->menu);
	}
	for (GtkWidget *c = gtk_widget_get_first_child(w->view); c; c = gtk_widget_get_next_sibling(c)) {
		if (GTK_IS_POPOVER(c)) {
			gtk_popover_popdown(GTK_POPOVER(c));
		}
	}
}
