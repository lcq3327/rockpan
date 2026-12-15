//go:build windows

package main

/*
#cgo windows LDFLAGS: -lole32 -luser32 -ladvapi32 -lshell32
#define COBJMACROS
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <objidl.h>
#include <ole2.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

extern void goWV2OnReady(uintptr_t sessID, uintptr_t hwndVal);
extern uintptr_t goWV2BeginCookieBatch(uintptr_t sessID);
extern void goWV2PushCookie(uintptr_t batchID, char *name, char *val, char *domain, char *path, int httpOnly, int secure);
extern void goWV2EndCookieBatch(uintptr_t batchID, char *sourceURL);
extern uintptr_t goWV2NewHeaderBatch(void);
extern void goWV2PushHeader(uintptr_t batchID, char *name, char *val);
extern uintptr_t goWV2OnResponseHeaders(uintptr_t sessID, char *uri, int statusCode, uintptr_t reqBatch, uintptr_t respBatch);
extern void goWV2OnResponseBody(uintptr_t sessID, uintptr_t evID, void *data, int dataLen);
extern void goWV2OnWebMessage(uintptr_t sessID, char *msgUTF8);

typedef struct RP_EventRegistrationToken {
	int64_t value;
} RP_EventRegistrationToken;

typedef struct RP_ICoreWebView2Cookie RP_ICoreWebView2Cookie;
typedef struct RP_ICoreWebView2CookieVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2Cookie *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2Cookie *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2Cookie *This);
	HRESULT (STDMETHODCALLTYPE *get_Name)(RP_ICoreWebView2Cookie *This, LPWSTR *name);
	HRESULT (STDMETHODCALLTYPE *get_Value)(RP_ICoreWebView2Cookie *This, LPWSTR *value);
	HRESULT (STDMETHODCALLTYPE *put_Value)(RP_ICoreWebView2Cookie *This, LPCWSTR value);
	HRESULT (STDMETHODCALLTYPE *get_Domain)(RP_ICoreWebView2Cookie *This, LPWSTR *domain);
	HRESULT (STDMETHODCALLTYPE *get_Path)(RP_ICoreWebView2Cookie *This, LPWSTR *path);
	HRESULT (STDMETHODCALLTYPE *get_Expires)(RP_ICoreWebView2Cookie *This, double *expires);
	HRESULT (STDMETHODCALLTYPE *put_Expires)(RP_ICoreWebView2Cookie *This, double expires);
	HRESULT (STDMETHODCALLTYPE *get_IsHttpOnly)(RP_ICoreWebView2Cookie *This, BOOL *isHttpOnly);
	HRESULT (STDMETHODCALLTYPE *put_IsHttpOnly)(RP_ICoreWebView2Cookie *This, BOOL isHttpOnly);
	HRESULT (STDMETHODCALLTYPE *get_SameSite)(RP_ICoreWebView2Cookie *This, int *sameSite);
	HRESULT (STDMETHODCALLTYPE *put_SameSite)(RP_ICoreWebView2Cookie *This, int sameSite);
	HRESULT (STDMETHODCALLTYPE *get_IsSecure)(RP_ICoreWebView2Cookie *This, BOOL *isSecure);
} RP_ICoreWebView2CookieVtbl;
struct RP_ICoreWebView2Cookie {
	RP_ICoreWebView2CookieVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2CookieList RP_ICoreWebView2CookieList;
typedef struct RP_ICoreWebView2CookieListVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2CookieList *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2CookieList *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2CookieList *This);
	HRESULT (STDMETHODCALLTYPE *get_Count)(RP_ICoreWebView2CookieList *This, UINT *count);
	HRESULT (STDMETHODCALLTYPE *GetValueAtIndex)(RP_ICoreWebView2CookieList *This, UINT index, RP_ICoreWebView2Cookie **cookie);
} RP_ICoreWebView2CookieListVtbl;
struct RP_ICoreWebView2CookieList {
	RP_ICoreWebView2CookieListVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2CookieManager RP_ICoreWebView2CookieManager;
typedef struct RP_ICoreWebView2CookieManagerVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2CookieManager *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2CookieManager *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2CookieManager *This);
	HRESULT (STDMETHODCALLTYPE *CreateCookie)(RP_ICoreWebView2CookieManager *This, LPCWSTR name, LPCWSTR value, LPCWSTR domain, LPCWSTR path, RP_ICoreWebView2Cookie **cookie);
	HRESULT (STDMETHODCALLTYPE *CopyCookie)(RP_ICoreWebView2CookieManager *This, RP_ICoreWebView2Cookie *cookieParam, RP_ICoreWebView2Cookie **cookie);
	HRESULT (STDMETHODCALLTYPE *GetCookies)(RP_ICoreWebView2CookieManager *This, LPCWSTR uri, void *handler);
} RP_ICoreWebView2CookieManagerVtbl;
struct RP_ICoreWebView2CookieManager {
	RP_ICoreWebView2CookieManagerVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2HttpHeadersIterator RP_ICoreWebView2HttpHeadersIterator;
typedef struct RP_ICoreWebView2HttpHeadersIteratorVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2HttpHeadersIterator *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2HttpHeadersIterator *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2HttpHeadersIterator *This);
	HRESULT (STDMETHODCALLTYPE *GetCurrentHeader)(RP_ICoreWebView2HttpHeadersIterator *This, LPWSTR *name, LPWSTR *value);
	HRESULT (STDMETHODCALLTYPE *get_HasCurrentHeader)(RP_ICoreWebView2HttpHeadersIterator *This, BOOL *hasCurrent);
	HRESULT (STDMETHODCALLTYPE *MoveNext)(RP_ICoreWebView2HttpHeadersIterator *This, BOOL *hasNext);
} RP_ICoreWebView2HttpHeadersIteratorVtbl;
struct RP_ICoreWebView2HttpHeadersIterator {
	RP_ICoreWebView2HttpHeadersIteratorVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2HttpRequestHeaders RP_ICoreWebView2HttpRequestHeaders;
typedef struct RP_ICoreWebView2HttpRequestHeadersVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2HttpRequestHeaders *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2HttpRequestHeaders *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2HttpRequestHeaders *This);
	HRESULT (STDMETHODCALLTYPE *GetHeader)(RP_ICoreWebView2HttpRequestHeaders *This, LPCWSTR name, LPWSTR *value);
	HRESULT (STDMETHODCALLTYPE *GetHeaders)(RP_ICoreWebView2HttpRequestHeaders *This, LPCWSTR name, RP_ICoreWebView2HttpHeadersIterator **iterator);
	HRESULT (STDMETHODCALLTYPE *Contains)(RP_ICoreWebView2HttpRequestHeaders *This, LPCWSTR name, BOOL *contains);
	HRESULT (STDMETHODCALLTYPE *SetHeader)(RP_ICoreWebView2HttpRequestHeaders *This, LPCWSTR name, LPCWSTR value);
	HRESULT (STDMETHODCALLTYPE *RemoveHeader)(RP_ICoreWebView2HttpRequestHeaders *This, LPCWSTR name);
	HRESULT (STDMETHODCALLTYPE *GetIterator)(RP_ICoreWebView2HttpRequestHeaders *This, RP_ICoreWebView2HttpHeadersIterator **iterator);
} RP_ICoreWebView2HttpRequestHeadersVtbl;
struct RP_ICoreWebView2HttpRequestHeaders {
	RP_ICoreWebView2HttpRequestHeadersVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2HttpResponseHeaders RP_ICoreWebView2HttpResponseHeaders;
typedef struct RP_ICoreWebView2HttpResponseHeadersVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2HttpResponseHeaders *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2HttpResponseHeaders *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2HttpResponseHeaders *This);
	HRESULT (STDMETHODCALLTYPE *AppendHeader)(RP_ICoreWebView2HttpResponseHeaders *This, LPCWSTR name, LPCWSTR value);
	HRESULT (STDMETHODCALLTYPE *Contains)(RP_ICoreWebView2HttpResponseHeaders *This, LPCWSTR name, BOOL *contains);
	HRESULT (STDMETHODCALLTYPE *GetHeader)(RP_ICoreWebView2HttpResponseHeaders *This, LPCWSTR name, LPWSTR *value);
	HRESULT (STDMETHODCALLTYPE *GetHeaders)(RP_ICoreWebView2HttpResponseHeaders *This, LPCWSTR name, RP_ICoreWebView2HttpHeadersIterator **iterator);
	HRESULT (STDMETHODCALLTYPE *GetIterator)(RP_ICoreWebView2HttpResponseHeaders *This, RP_ICoreWebView2HttpHeadersIterator **iterator);
} RP_ICoreWebView2HttpResponseHeadersVtbl;
struct RP_ICoreWebView2HttpResponseHeaders {
	RP_ICoreWebView2HttpResponseHeadersVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2WebResourceRequest RP_ICoreWebView2WebResourceRequest;
typedef struct RP_ICoreWebView2WebResourceRequestVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2WebResourceRequest *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2WebResourceRequest *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2WebResourceRequest *This);
	HRESULT (STDMETHODCALLTYPE *get_Uri)(RP_ICoreWebView2WebResourceRequest *This, LPWSTR *uri);
	HRESULT (STDMETHODCALLTYPE *put_Uri)(RP_ICoreWebView2WebResourceRequest *This, LPCWSTR uri);
	HRESULT (STDMETHODCALLTYPE *get_Method)(RP_ICoreWebView2WebResourceRequest *This, LPWSTR *method);
	HRESULT (STDMETHODCALLTYPE *put_Method)(RP_ICoreWebView2WebResourceRequest *This, LPCWSTR method);
	HRESULT (STDMETHODCALLTYPE *get_Content)(RP_ICoreWebView2WebResourceRequest *This, IStream **content);
	HRESULT (STDMETHODCALLTYPE *put_Content)(RP_ICoreWebView2WebResourceRequest *This, IStream *content);
	HRESULT (STDMETHODCALLTYPE *get_Headers)(RP_ICoreWebView2WebResourceRequest *This, RP_ICoreWebView2HttpRequestHeaders **headers);
} RP_ICoreWebView2WebResourceRequestVtbl;
struct RP_ICoreWebView2WebResourceRequest {
	RP_ICoreWebView2WebResourceRequestVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2WebResourceResponseView RP_ICoreWebView2WebResourceResponseView;
typedef struct RP_ICoreWebView2WebResourceResponseViewVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2WebResourceResponseView *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2WebResourceResponseView *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2WebResourceResponseView *This);
	HRESULT (STDMETHODCALLTYPE *get_Headers)(RP_ICoreWebView2WebResourceResponseView *This, RP_ICoreWebView2HttpResponseHeaders **headers);
	HRESULT (STDMETHODCALLTYPE *get_StatusCode)(RP_ICoreWebView2WebResourceResponseView *This, int *statusCode);
	HRESULT (STDMETHODCALLTYPE *get_ReasonPhrase)(RP_ICoreWebView2WebResourceResponseView *This, LPWSTR *reasonPhrase);
	HRESULT (STDMETHODCALLTYPE *GetContent)(RP_ICoreWebView2WebResourceResponseView *This, void *handler);
} RP_ICoreWebView2WebResourceResponseViewVtbl;
struct RP_ICoreWebView2WebResourceResponseView {
	RP_ICoreWebView2WebResourceResponseViewVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2WebResourceResponseReceivedEventArgs RP_ICoreWebView2WebResourceResponseReceivedEventArgs;
typedef struct RP_ICoreWebView2WebResourceResponseReceivedEventArgsVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2WebResourceResponseReceivedEventArgs *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2WebResourceResponseReceivedEventArgs *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2WebResourceResponseReceivedEventArgs *This);
	HRESULT (STDMETHODCALLTYPE *get_Request)(RP_ICoreWebView2WebResourceResponseReceivedEventArgs *This, RP_ICoreWebView2WebResourceRequest **request);
	HRESULT (STDMETHODCALLTYPE *get_Response)(RP_ICoreWebView2WebResourceResponseReceivedEventArgs *This, RP_ICoreWebView2WebResourceResponseView **response);
} RP_ICoreWebView2WebResourceResponseReceivedEventArgsVtbl;
struct RP_ICoreWebView2WebResourceResponseReceivedEventArgs {
	RP_ICoreWebView2WebResourceResponseReceivedEventArgsVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2WebMessageReceivedEventArgs RP_ICoreWebView2WebMessageReceivedEventArgs;
typedef struct RP_ICoreWebView2WebMessageReceivedEventArgsVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2WebMessageReceivedEventArgs *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2WebMessageReceivedEventArgs *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2WebMessageReceivedEventArgs *This);
	HRESULT (STDMETHODCALLTYPE *get_Source)(RP_ICoreWebView2WebMessageReceivedEventArgs *This, LPWSTR *source);
	HRESULT (STDMETHODCALLTYPE *get_WebMessageAsJson)(RP_ICoreWebView2WebMessageReceivedEventArgs *This, LPWSTR *webMessageAsJson);
	HRESULT (STDMETHODCALLTYPE *TryGetWebMessageAsString)(RP_ICoreWebView2WebMessageReceivedEventArgs *This, LPWSTR *webMessageAsString);
} RP_ICoreWebView2WebMessageReceivedEventArgsVtbl;
struct RP_ICoreWebView2WebMessageReceivedEventArgs {
	RP_ICoreWebView2WebMessageReceivedEventArgsVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2 RP_ICoreWebView2;
typedef struct RP_ICoreWebView2Vtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2 *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2 *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2 *This);
	void *get_Settings;
	HRESULT (STDMETHODCALLTYPE *get_Source)(RP_ICoreWebView2 *This, LPWSTR *uri);
	HRESULT (STDMETHODCALLTYPE *Navigate)(RP_ICoreWebView2 *This, LPCWSTR uri);
	void *NavigateToString;
	void *add_NavigationStarting;
	void *remove_NavigationStarting;
	void *add_ContentLoading;
	void *remove_ContentLoading;
	void *add_SourceChanged;
	void *remove_SourceChanged;
	void *add_HistoryChanged;
	void *remove_HistoryChanged;
	HRESULT (STDMETHODCALLTYPE *add_NavigationCompleted)(RP_ICoreWebView2 *This, void *handler, RP_EventRegistrationToken *token);
	void *remove_NavigationCompleted;
	void *add_FrameNavigationStarting;
	void *remove_FrameNavigationStarting;
	void *add_FrameNavigationCompleted;
	void *remove_FrameNavigationCompleted;
	void *add_ScriptDialogOpening;
	void *remove_ScriptDialogOpening;
	void *add_PermissionRequested;
	void *remove_PermissionRequested;
	void *add_ProcessFailed;
	void *remove_ProcessFailed;
	HRESULT (STDMETHODCALLTYPE *AddScriptToExecuteOnDocumentCreated)(RP_ICoreWebView2 *This, LPCWSTR javaScript, void *handler);
	void *RemoveScriptToExecuteOnDocumentCreated;
	void *ExecuteScript;
	void *CapturePreview;
	void *Reload;
	void *PostWebMessageAsJson;
	void *PostWebMessageAsString;
	HRESULT (STDMETHODCALLTYPE *add_WebMessageReceived)(RP_ICoreWebView2 *This, void *handler, RP_EventRegistrationToken *token);
	void *remove_WebMessageReceived;
	void *CallDevToolsProtocolMethod;
	void *get_BrowserProcessId;
	void *get_CanGoBack;
	void *get_CanGoForward;
	void *GoBack;
	void *GoForward;
	void *GetDevToolsProtocolEventReceiver;
	void *Stop;
	void *add_NewWindowRequested;
	void *remove_NewWindowRequested;
	void *add_DocumentTitleChanged;
	void *remove_DocumentTitleChanged;
	void *get_DocumentTitle;
	void *AddHostObjectToScript;
	void *RemoveHostObjectFromScript;
	void *OpenDevToolsWindow;
	void *add_ContainsFullScreenElementChanged;
	void *remove_ContainsFullScreenElementChanged;
	void *get_ContainsFullScreenElement;
	void *add_WebResourceRequested;
	void *remove_WebResourceRequested;
	void *AddWebResourceRequestedFilter;
	void *RemoveWebResourceRequestedFilter;
	void *add_WindowCloseRequested;
	void *remove_WindowCloseRequested;
	// ICoreWebView2_2 扩展方法从索引 61 起
	HRESULT (STDMETHODCALLTYPE *add_WebResourceResponseReceived)(RP_ICoreWebView2 *This, void *handler, RP_EventRegistrationToken *token);
	void *remove_WebResourceResponseReceived;
	void *NavigateWithWebResourceRequest;
	void *add_DOMContentLoaded;
	void *remove_DOMContentLoaded;
	HRESULT (STDMETHODCALLTYPE *get_CookieManager)(RP_ICoreWebView2 *This, RP_ICoreWebView2CookieManager **cookieManager);
	void *get_Environment;
} RP_ICoreWebView2Vtbl;
struct RP_ICoreWebView2 {
	RP_ICoreWebView2Vtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2Controller RP_ICoreWebView2Controller;
typedef struct RP_ICoreWebView2ControllerVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2Controller *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2Controller *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2Controller *This);
	HRESULT (STDMETHODCALLTYPE *get_IsVisible)(RP_ICoreWebView2Controller *This, BOOL *isVisible);
	HRESULT (STDMETHODCALLTYPE *put_IsVisible)(RP_ICoreWebView2Controller *This, BOOL isVisible);
	HRESULT (STDMETHODCALLTYPE *get_Bounds)(RP_ICoreWebView2Controller *This, RECT *bounds);
	HRESULT (STDMETHODCALLTYPE *put_Bounds)(RP_ICoreWebView2Controller *This, RECT bounds);
	void *get_ZoomFactor;
	void *put_ZoomFactor;
	void *add_ZoomFactorChanged;
	void *remove_ZoomFactorChanged;
	void *SetBoundsAndZoomFactor;
	void *MoveFocus;
	void *add_MoveFocusRequested;
	void *remove_MoveFocusRequested;
	void *add_GotFocus;
	void *remove_GotFocus;
	void *add_LostFocus;
	void *remove_LostFocus;
	void *add_AcceleratorKeyPressed;
	void *remove_AcceleratorKeyPressed;
	void *get_ParentWindow;
	void *put_ParentWindow;
	void *NotifyParentWindowPositionChanged;
	HRESULT (STDMETHODCALLTYPE *Close)(RP_ICoreWebView2Controller *This);
	HRESULT (STDMETHODCALLTYPE *get_CoreWebView2)(RP_ICoreWebView2Controller *This, RP_ICoreWebView2 **coreWebView2);
} RP_ICoreWebView2ControllerVtbl;
struct RP_ICoreWebView2Controller {
	RP_ICoreWebView2ControllerVtbl *lpVtbl;
};

typedef struct RP_ICoreWebView2Environment RP_ICoreWebView2Environment;
typedef struct RP_ICoreWebView2EnvironmentVtbl {
	HRESULT (STDMETHODCALLTYPE *QueryInterface)(RP_ICoreWebView2Environment *This, REFIID riid, void **ppvObject);
	ULONG (STDMETHODCALLTYPE *AddRef)(RP_ICoreWebView2Environment *This);
	ULONG (STDMETHODCALLTYPE *Release)(RP_ICoreWebView2Environment *This);
	HRESULT (STDMETHODCALLTYPE *CreateCoreWebView2Controller)(RP_ICoreWebView2Environment *This, HWND parentWindow, void *handler);
} RP_ICoreWebView2EnvironmentVtbl;
struct RP_ICoreWebView2Environment {
	RP_ICoreWebView2EnvironmentVtbl *lpVtbl;
};

static const IID RP_IID_IUnknown = {0x00000000,0x0000,0x0000,{0xC0,0x00,0x00,0x00,0x00,0x00,0x00,0x46}};
static const IID RP_IID_ICoreWebView2_2 = {0x9E8F0CF8,0xE670,0x4B5E,{0xB2,0xBC,0x73,0xE0,0x61,0xE3,0x18,0x4C}};
static const IID RP_IID_EnvCompleted = {0x4E8A3389,0xC9D8,0x4BD2,{0xB6,0xB5,0x12,0x4F,0xEE,0x6C,0xC1,0x4D}};
static const IID RP_IID_CtrlCompleted = {0x6C4819F3,0xC9B7,0x4260,{0x81,0x27,0xC9,0xF5,0xBD,0xE7,0xF6,0x8C}};
static const IID RP_IID_GetCookiesCompleted = {0x5A4F5069,0x5C15,0x47C3,{0x86,0x46,0xF4,0xDE,0x1C,0x11,0x66,0x70}};
static const IID RP_IID_NavCompleted = {0xD33A35BF,0x1C49,0x4F98,{0x93,0xAB,0x00,0x6E,0x05,0x33,0xFE,0x1C}};
static const IID RP_IID_WebRespReceived = {0x7DE9898A,0x24F5,0x40C3,{0xA2,0xDE,0xD4,0xF4,0x58,0xE6,0x98,0x28}};
static const IID RP_IID_GetContentCompleted = {0x875738E1,0x9FA2,0x40E3,{0x8B,0x74,0x2E,0x89,0x72,0xDD,0x6F,0xE7}};
static const IID RP_IID_WebMsgReceived = {0x57213F19,0x00E6,0x49FA,{0x8E,0x07,0x89,0x8E,0xA0,0x1E,0xCB,0xD2}};

#define RP_WM_CLOSE_OK        (WM_APP + 1)
#define RP_WM_INIT_FAIL       (WM_APP + 2)
#define RP_TIMER_COOKIES      1
#define RP_TIMER_HEADLESS_TTL 2
#define RP_MAX_ORIGINS        16
#define RP_MAX_BODY_CAP       (256 * 1024)

typedef struct RP_CaptureState RP_CaptureState;

typedef struct RP_HandlerBase {
	void **lpVtbl;
	LONG refCount;
	IID ownIID;
	RP_CaptureState *state;
	uintptr_t extraID;
	LPWSTR originCopy;
} RP_HandlerBase;

struct RP_CaptureState {
	uintptr_t sessID;
	HWND hwnd;
	LPWSTR targetURL;
	LPWSTR initScript;
	LPWSTR origins[RP_MAX_ORIGINS];
	int originCount;
	int headless;
	int initFailed;
	int closing;
	RP_ICoreWebView2Controller *ctrl;
	RP_ICoreWebView2 *wv2;
	RP_ICoreWebView2 *wv2_2;
	RP_ICoreWebView2CookieManager *cookieMgr;
};

static char *rp_wide_to_utf8(LPCWSTR ws) {
	if (!ws) return NULL;
	int len = WideCharToMultiByte(CP_UTF8, 0, ws, -1, NULL, 0, NULL, NULL);
	if (len <= 0) return NULL;
	char *out = (char *)malloc((size_t)len);
	if (!out) return NULL;
	WideCharToMultiByte(CP_UTF8, 0, ws, -1, out, len, NULL, NULL);
	return out;
}

static LPWSTR rp_utf8_to_wide(const char *s) {
	if (!s || !s[0]) return NULL;
	int len = MultiByteToWideChar(CP_UTF8, 0, s, -1, NULL, 0);
	if (len <= 0) return NULL;
	LPWSTR out = (LPWSTR)calloc((size_t)len, sizeof(WCHAR));
	if (!out) return NULL;
	MultiByteToWideChar(CP_UTF8, 0, s, -1, out, len);
	return out;
}

static HRESULT STDMETHODCALLTYPE rp_qi(void *This, REFIID riid, void **ppv) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	if (!ppv) return E_POINTER;
	if (memcmp(riid, &RP_IID_IUnknown, sizeof(IID)) == 0 || memcmp(riid, &h->ownIID, sizeof(IID)) == 0) {
		*ppv = This;
		InterlockedIncrement(&h->refCount);
		return S_OK;
	}
	*ppv = NULL;
	return E_NOINTERFACE;
}

static ULONG STDMETHODCALLTYPE rp_addref(void *This) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	return (ULONG)InterlockedIncrement(&h->refCount);
}

static ULONG STDMETHODCALLTYPE rp_release(void *This) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	LONG r = InterlockedDecrement(&h->refCount);
	if (r == 0) {
		if (h->originCopy) free(h->originCopy);
		free(h);
	}
	return (ULONG)r;
}

static HRESULT STDMETHODCALLTYPE rp_get_cookies_invoke(void *This, HRESULT errorCode, RP_ICoreWebView2CookieList *list) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	RP_CaptureState *st = h->state;
	if (FAILED(errorCode) || !list || !st || st->closing) {
		return S_OK;
	}
	UINT count = 0;
	if (FAILED(list->lpVtbl->get_Count(list, &count)) || count == 0) {
		return S_OK;
	}
	uintptr_t batchID = goWV2BeginCookieBatch(st->sessID);
	for (UINT i = 0; i < count; i++) {
		RP_ICoreWebView2Cookie *ck = NULL;
		if (FAILED(list->lpVtbl->GetValueAtIndex(list, i, &ck)) || !ck) {
			continue;
		}
		LPWSTR wName = NULL, wVal = NULL, wDom = NULL, wPath = NULL;
		BOOL isHttpOnly = FALSE, isSecure = FALSE;
		ck->lpVtbl->get_Name(ck, &wName);
		ck->lpVtbl->get_Value(ck, &wVal);
		ck->lpVtbl->get_Domain(ck, &wDom);
		ck->lpVtbl->get_Path(ck, &wPath);
		ck->lpVtbl->get_IsHttpOnly(ck, &isHttpOnly);
		ck->lpVtbl->get_IsSecure(ck, &isSecure);

		char *cName = rp_wide_to_utf8(wName);
		char *cVal = rp_wide_to_utf8(wVal);
		char *cDom = rp_wide_to_utf8(wDom);
		char *cPath = rp_wide_to_utf8(wPath);
		goWV2PushCookie(batchID, cName, cVal, cDom, cPath, isHttpOnly ? 1 : 0, isSecure ? 1 : 0);

		if (cName) free(cName);
		if (cVal) free(cVal);
		if (cDom) free(cDom);
		if (cPath) free(cPath);
		if (wName) CoTaskMemFree(wName);
		if (wVal) CoTaskMemFree(wVal);
		if (wDom) CoTaskMemFree(wDom);
		if (wPath) CoTaskMemFree(wPath);
		ck->lpVtbl->Release(ck);
	}
	char *srcUTF8 = rp_wide_to_utf8(h->originCopy);
	goWV2EndCookieBatch(batchID, srcUTF8);
	if (srcUTF8) free(srcUTF8);
	return S_OK;
}

static void *rp_get_cookies_vtbl[4] = {
	(void *)rp_qi,
	(void *)rp_addref,
	(void *)rp_release,
	(void *)rp_get_cookies_invoke
};

static void rp_query_cookies_for_uri(RP_CaptureState *st, LPCWSTR uriW) {
	if (!st || !st->cookieMgr || st->closing) return;
	RP_HandlerBase *h = (RP_HandlerBase *)calloc(1, sizeof(RP_HandlerBase));
	if (!h) return;
	h->lpVtbl = rp_get_cookies_vtbl;
	h->refCount = 1;
	h->ownIID = RP_IID_GetCookiesCompleted;
	h->state = st;
	if (uriW && uriW[0]) {
		size_t n = wcslen(uriW) + 1;
		h->originCopy = (LPWSTR)calloc(n, sizeof(WCHAR));
		if (h->originCopy) wcsncpy(h->originCopy, uriW, n - 1);
	}
	st->cookieMgr->lpVtbl->GetCookies(st->cookieMgr, uriW ? uriW : L"", (void *)h);
	h->lpVtbl = rp_get_cookies_vtbl;
	rp_release(h);
}

static void rp_poll_all_cookies(RP_CaptureState *st) {
	if (!st || !st->cookieMgr || st->closing) return;
	rp_query_cookies_for_uri(st, L"");
	if (st->wv2) {
		LPWSTR curSrc = NULL;
		if (SUCCEEDED(st->wv2->lpVtbl->get_Source(st->wv2, &curSrc)) && curSrc) {
			if (curSrc[0]) rp_query_cookies_for_uri(st, curSrc);
			CoTaskMemFree(curSrc);
		}
	}
	for (int i = 0; i < st->originCount; i++) {
		if (st->origins[i]) {
			rp_query_cookies_for_uri(st, st->origins[i]);
		}
	}
}

static HRESULT STDMETHODCALLTYPE rp_get_content_invoke(void *This, HRESULT errorCode, IStream *content) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	RP_CaptureState *st = h->state;
	if (!st || st->closing || h->extraID == 0) {
		return S_OK;
	}
	if (FAILED(errorCode) || !content) {
		goWV2OnResponseBody(st->sessID, h->extraID, NULL, 0);
		return S_OK;
	}
	char *buf = (char *)malloc(RP_MAX_BODY_CAP);
	if (!buf) {
		goWV2OnResponseBody(st->sessID, h->extraID, NULL, 0);
		return S_OK;
	}
	ULONG total = 0;
	while (total < RP_MAX_BODY_CAP) {
		ULONG cb = 0;
		HRESULT hr = content->lpVtbl->Read(content, buf + total, (ULONG)(RP_MAX_BODY_CAP - total), &cb);
		if (cb == 0 || FAILED(hr)) {
			break;
		}
		total += cb;
		if (hr == S_FALSE) {
			break;
		}
	}
	goWV2OnResponseBody(st->sessID, h->extraID, buf, (int)total);
	SecureZeroMemory(buf, total);
	free(buf);
	return S_OK;
}

static void *rp_get_content_vtbl[4] = {
	(void *)rp_qi,
	(void *)rp_addref,
	(void *)rp_release,
	(void *)rp_get_content_invoke
};

static void rp_collect_headers_iter(RP_ICoreWebView2HttpHeadersIterator *it, uintptr_t batchID) {
	if (!it) return;
	BOOL has = FALSE;
	while (SUCCEEDED(it->lpVtbl->get_HasCurrentHeader(it, &has)) && has) {
		LPWSTR wK = NULL, wV = NULL;
		if (SUCCEEDED(it->lpVtbl->GetCurrentHeader(it, &wK, &wV))) {
			char *cK = rp_wide_to_utf8(wK);
			char *cV = rp_wide_to_utf8(wV);
			goWV2PushHeader(batchID, cK, cV);
			if (cK) free(cK);
			if (cV) free(cV);
		}
		if (wK) CoTaskMemFree(wK);
		if (wV) CoTaskMemFree(wV);
		BOOL next = FALSE;
		if (FAILED(it->lpVtbl->MoveNext(it, &next)) || !next) break;
	}
}

static HRESULT STDMETHODCALLTYPE rp_resp_received_invoke(void *This, RP_ICoreWebView2 *sender, RP_ICoreWebView2WebResourceResponseReceivedEventArgs *args) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	RP_CaptureState *st = h->state;
	if (!st || st->closing || !args) return S_OK;

	RP_ICoreWebView2WebResourceRequest *req = NULL;
	RP_ICoreWebView2WebResourceResponseView *resp = NULL;
	LPWSTR wUri = NULL;
	int statusCode = 0;
	uintptr_t reqBatch = goWV2NewHeaderBatch();
	uintptr_t respBatch = goWV2NewHeaderBatch();

	if (SUCCEEDED(args->lpVtbl->get_Request(args, &req)) && req) {
		req->lpVtbl->get_Uri(req, &wUri);
		RP_ICoreWebView2HttpRequestHeaders *rqHdrs = NULL;
		if (SUCCEEDED(req->lpVtbl->get_Headers(req, &rqHdrs)) && rqHdrs) {
			RP_ICoreWebView2HttpHeadersIterator *it = NULL;
			if (SUCCEEDED(rqHdrs->lpVtbl->GetIterator(rqHdrs, &it)) && it) {
				rp_collect_headers_iter(it, reqBatch);
				it->lpVtbl->Release(it);
			}
			rqHdrs->lpVtbl->Release(rqHdrs);
		}
	}

	if (SUCCEEDED(args->lpVtbl->get_Response(args, &resp)) && resp) {
		resp->lpVtbl->get_StatusCode(resp, &statusCode);
		RP_ICoreWebView2HttpResponseHeaders *rsHdrs = NULL;
		if (SUCCEEDED(resp->lpVtbl->get_Headers(resp, &rsHdrs)) && rsHdrs) {
			RP_ICoreWebView2HttpHeadersIterator *it = NULL;
			if (SUCCEEDED(rsHdrs->lpVtbl->GetIterator(rsHdrs, &it)) && it) {
				rp_collect_headers_iter(it, respBatch);
				it->lpVtbl->Release(it);
			}
			rsHdrs->lpVtbl->Release(rsHdrs);
		}
	}

	char *uriUTF8 = rp_wide_to_utf8(wUri);
	uintptr_t evID = goWV2OnResponseHeaders(st->sessID, uriUTF8, statusCode, reqBatch, respBatch);
	if (uriUTF8) free(uriUTF8);
	if (wUri) CoTaskMemFree(wUri);
	if (req) req->lpVtbl->Release(req);

	if (evID != 0 && resp) {
		RP_HandlerBase *ch = (RP_HandlerBase *)calloc(1, sizeof(RP_HandlerBase));
		if (ch) {
			ch->lpVtbl = rp_get_content_vtbl;
			ch->refCount = 1;
			ch->ownIID = RP_IID_GetContentCompleted;
			ch->state = st;
			ch->extraID = evID;
			resp->lpVtbl->GetContent(resp, (void *)ch);
			rp_release(ch);
		}
	}
	if (resp) resp->lpVtbl->Release(resp);

	rp_poll_all_cookies(st);
	return S_OK;
}

static void *rp_resp_received_vtbl[4] = {
	(void *)rp_qi,
	(void *)rp_addref,
	(void *)rp_release,
	(void *)rp_resp_received_invoke
};

static HRESULT STDMETHODCALLTYPE rp_nav_completed_invoke(void *This, RP_ICoreWebView2 *sender, void *args) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	RP_CaptureState *st = h->state;
	if (st && !st->closing) {
		rp_poll_all_cookies(st);
	}
	return S_OK;
}

static void *rp_nav_completed_vtbl[4] = {
	(void *)rp_qi,
	(void *)rp_addref,
	(void *)rp_release,
	(void *)rp_nav_completed_invoke
};

static HRESULT STDMETHODCALLTYPE rp_web_msg_invoke(void *This, RP_ICoreWebView2 *sender, RP_ICoreWebView2WebMessageReceivedEventArgs *args) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	RP_CaptureState *st = h->state;
	if (!st || st->closing || !args) return S_OK;

	LPWSTR wMsg = NULL;
	if (SUCCEEDED(args->lpVtbl->TryGetWebMessageAsString(args, &wMsg)) && wMsg) {
		char *msgUTF8 = rp_wide_to_utf8(wMsg);
		if (msgUTF8) {
			goWV2OnWebMessage(st->sessID, msgUTF8);
			free(msgUTF8);
		}
		CoTaskMemFree(wMsg);
	}
	return S_OK;
}

static void *rp_web_msg_vtbl[4] = {
	(void *)rp_qi,
	(void *)rp_addref,
	(void *)rp_release,
	(void *)rp_web_msg_invoke
};

static RP_HandlerBase *rp_new_handler(void **vtbl, IID iid, RP_CaptureState *st) {
	RP_HandlerBase *h = (RP_HandlerBase *)calloc(1, sizeof(RP_HandlerBase));
	if (!h) return NULL;
	h->lpVtbl = vtbl;
	h->refCount = 1;
	h->ownIID = iid;
	h->state = st;
	return h;
}

static HRESULT STDMETHODCALLTYPE rp_ctrl_completed_invoke(void *This, HRESULT result, RP_ICoreWebView2Controller *ctrl) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	RP_CaptureState *st = h->state;
	if (!st || st->closing) return S_OK;
	if (FAILED(result) || !ctrl) {
		st->initFailed = 1;
		PostMessageW(st->hwnd, RP_WM_INIT_FAIL, 0, 0);
		return S_OK;
	}

	ctrl->lpVtbl->AddRef(ctrl);
	st->ctrl = ctrl;

	RP_ICoreWebView2 *wv2 = NULL;
	if (FAILED(ctrl->lpVtbl->get_CoreWebView2(ctrl, &wv2)) || !wv2) {
		st->initFailed = 1;
		PostMessageW(st->hwnd, RP_WM_INIT_FAIL, 0, 0);
		return S_OK;
	}
	st->wv2 = wv2;

	RECT rc;
	GetClientRect(st->hwnd, &rc);
	ctrl->lpVtbl->put_Bounds(ctrl, rc);
	ctrl->lpVtbl->put_IsVisible(ctrl, TRUE);

	RP_ICoreWebView2 *wv2_2 = NULL;
	if (SUCCEEDED(wv2->lpVtbl->QueryInterface(wv2, &RP_IID_ICoreWebView2_2, (void **)&wv2_2)) && wv2_2) {
		st->wv2_2 = wv2_2;
		RP_ICoreWebView2CookieManager *cm = NULL;
		if (SUCCEEDED(wv2_2->lpVtbl->get_CookieManager(wv2_2, &cm)) && cm) {
			st->cookieMgr = cm;
		}
		RP_HandlerBase *rh = rp_new_handler(rp_resp_received_vtbl, RP_IID_WebRespReceived, st);
		if (rh) {
			RP_EventRegistrationToken tok;
			wv2_2->lpVtbl->add_WebResourceResponseReceived(wv2_2, (void *)rh, &tok);
			rp_release(rh);
		}
	}

	RP_HandlerBase *nh = rp_new_handler(rp_nav_completed_vtbl, RP_IID_NavCompleted, st);
	if (nh) {
		RP_EventRegistrationToken tok;
		wv2->lpVtbl->add_NavigationCompleted(wv2, (void *)nh, &tok);
		rp_release(nh);
	}

	RP_HandlerBase *mh = rp_new_handler(rp_web_msg_vtbl, RP_IID_WebMsgReceived, st);
	if (mh) {
		RP_EventRegistrationToken tok;
		wv2->lpVtbl->add_WebMessageReceived(wv2, (void *)mh, &tok);
		rp_release(mh);
	}

	if (st->initScript && st->initScript[0]) {
		wv2->lpVtbl->AddScriptToExecuteOnDocumentCreated(wv2, st->initScript, NULL);
	}
	if (st->targetURL && st->targetURL[0]) {
		wv2->lpVtbl->Navigate(wv2, st->targetURL);
	}

	SetTimer(st->hwnd, RP_TIMER_COOKIES, 750, NULL);
	if (st->headless) {
		SetTimer(st->hwnd, RP_TIMER_HEADLESS_TTL, 300000, NULL);
	}
	goWV2OnReady(st->sessID, (uintptr_t)st->hwnd);
	return S_OK;
}

static void *rp_ctrl_completed_vtbl[4] = {
	(void *)rp_qi,
	(void *)rp_addref,
	(void *)rp_release,
	(void *)rp_ctrl_completed_invoke
};

static HRESULT STDMETHODCALLTYPE rp_env_completed_invoke(void *This, HRESULT result, RP_ICoreWebView2Environment *env) {
	RP_HandlerBase *h = (RP_HandlerBase *)This;
	RP_CaptureState *st = h->state;
	if (!st || st->closing) return S_OK;
	if (FAILED(result) || !env) {
		st->initFailed = 1;
		PostMessageW(st->hwnd, RP_WM_INIT_FAIL, 0, 0);
		return S_OK;
	}
	RP_HandlerBase *ch = rp_new_handler(rp_ctrl_completed_vtbl, RP_IID_CtrlCompleted, st);
	if (!ch) {
		st->initFailed = 1;
		PostMessageW(st->hwnd, RP_WM_INIT_FAIL, 0, 0);
		return E_OUTOFMEMORY;
	}
	HRESULT hr = env->lpVtbl->CreateCoreWebView2Controller(env, st->hwnd, (void *)ch);
	rp_release(ch);
	if (FAILED(hr)) {
		st->initFailed = 1;
		PostMessageW(st->hwnd, RP_WM_INIT_FAIL, 0, 0);
	}
	return S_OK;
}

static void *rp_env_completed_vtbl[4] = {
	(void *)rp_qi,
	(void *)rp_addref,
	(void *)rp_release,
	(void *)rp_env_completed_invoke
};

typedef HRESULT (STDMETHODCALLTYPE *RP_CreateEnvWithOptsFn)(LPCWSTR, LPCWSTR, void *, void *);
typedef HRESULT (STDMETHODCALLTYPE *RP_CreateEnvInternalFn)(BOOL, int, LPCWSTR, void *, void *);

static HRESULT rp_create_wv2_env(LPCWSTR userDataDir, void *envHandler) {
	HMODULE loaderMod = LoadLibraryW(L"WebView2Loader.dll");
	if (loaderMod) {
		RP_CreateEnvWithOptsFn fn = (RP_CreateEnvWithOptsFn)GetProcAddress(loaderMod, "CreateCoreWebView2EnvironmentWithOptions");
		if (fn) {
			HRESULT hr = fn(NULL, userDataDir, NULL, envHandler);
			if (SUCCEEDED(hr)) return hr;
		}
		FreeLibrary(loaderMod);
	}

	const WCHAR *subKey = L"SOFTWARE\\Microsoft\\EdgeUpdate\\ClientState\\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}";
	HKEY roots[2] = {HKEY_LOCAL_MACHINE, HKEY_CURRENT_USER};
	for (int r = 0; r < 2; r++) {
		HKEY hk = NULL;
		if (RegOpenKeyExW(roots[r], subKey, 0, KEY_READ | KEY_WOW64_32KEY, &hk) != ERROR_SUCCESS) {
			continue;
		}
		WCHAR ebPath[MAX_PATH] = {0};
		DWORD cb = sizeof(ebPath) - sizeof(WCHAR);
		DWORD typ = 0;
		LONG qres = RegQueryValueExW(hk, L"EBWebView", NULL, &typ, (LPBYTE)ebPath, &cb);
		RegCloseKey(hk);
		if (qres != ERROR_SUCCESS || !ebPath[0]) {
			continue;
		}
		WCHAR dllPath[MAX_PATH * 2] = {0};
#if defined(__aarch64__) || defined(_M_ARM64)
		const WCHAR *archDir = L"\\EBWebView\\arm64\\EmbeddedBrowserWebView.dll";
#elif defined(__x86_64__) || defined(_M_X64)
		const WCHAR *archDir = L"\\EBWebView\\x64\\EmbeddedBrowserWebView.dll";
#else
		const WCHAR *archDir = L"\\EBWebView\\x86\\EmbeddedBrowserWebView.dll";
#endif
		wcsncpy(dllPath, ebPath, MAX_PATH - 1);
		size_t curLen = wcslen(dllPath);
		if (curLen > 0 && dllPath[curLen - 1] == L'\\') {
			dllPath[curLen - 1] = 0;
		}
		wcsncat(dllPath, archDir, (MAX_PATH * 2 - 1) - wcslen(dllPath));
		HMODULE ebMod = LoadLibraryW(dllPath);
		if (ebMod) {
			RP_CreateEnvInternalFn fnInt = (RP_CreateEnvInternalFn)GetProcAddress(ebMod, "CreateWebViewEnvironmentWithOptionsInternal");
			if (fnInt) {
				HRESULT hr = fnInt(TRUE, 0, userDataDir, NULL, envHandler);
				if (SUCCEEDED(hr)) return hr;
			}
		}
	}
	return E_FAIL;
}

static LRESULT CALLBACK rp_wv2_wndproc(HWND hwnd, UINT msg, WPARAM wParam, LPARAM lParam) {
	RP_CaptureState *st = (RP_CaptureState *)GetWindowLongPtrW(hwnd, GWLP_USERDATA);
	switch (msg) {
	case WM_SIZE:
		if (st && st->ctrl) {
			RECT rc;
			GetClientRect(hwnd, &rc);
			st->ctrl->lpVtbl->put_Bounds(st->ctrl, rc);
		}
		return 0;
	case WM_TIMER:
		if (wParam == RP_TIMER_COOKIES && st) {
			rp_poll_all_cookies(st);
		} else if (wParam == RP_TIMER_HEADLESS_TTL && st) {
			st->closing = 1;
			DestroyWindow(hwnd);
		}
		return 0;
	case RP_WM_INIT_FAIL:
		if (st) st->initFailed = 1;
		DestroyWindow(hwnd);
		return 0;
	case RP_WM_CLOSE_OK:
		if (st) st->closing = 1;
		DestroyWindow(hwnd);
		return 0;
	case WM_CLOSE:
		if (st) st->closing = 1;
		DestroyWindow(hwnd);
		return 0;
	case WM_DESTROY:
		KillTimer(hwnd, RP_TIMER_COOKIES);
		KillTimer(hwnd, RP_TIMER_HEADLESS_TTL);
		if (st) {
			st->closing = 1;
			if (st->cookieMgr) {
				st->cookieMgr->lpVtbl->Release(st->cookieMgr);
				st->cookieMgr = NULL;
			}
			if (st->wv2_2) {
				st->wv2_2->lpVtbl->Release(st->wv2_2);
				st->wv2_2 = NULL;
			}
			if (st->wv2) {
				st->wv2->lpVtbl->Release(st->wv2);
				st->wv2 = NULL;
			}
			if (st->ctrl) {
				st->ctrl->lpVtbl->Close(st->ctrl);
				st->ctrl->lpVtbl->Release(st->ctrl);
				st->ctrl = NULL;
			}
		}
		PostQuitMessage(0);
		return 0;
	}
	return DefWindowProcW(hwnd, msg, wParam, lParam);
}

static void rp_request_close_hwnd(uintptr_t hwndVal) {
	HWND hwnd = (HWND)hwndVal;
	if (hwnd) {
		PostMessageW(hwnd, RP_WM_CLOSE_OK, 0, 0);
	}
}

static int rp_wv2_run(
	uintptr_t sessID,
	const char *titleUTF8,
	const char *urlUTF8,
	const char *userDataUTF8,
	const char *scriptUTF8,
	const char *originsUTF8,
	int headless,
	uintptr_t *outHWND
) {
	HRESULT comHr = CoInitializeEx(NULL, COINIT_APARTMENTTHREADED);
	HINSTANCE hInst = GetModuleHandleW(NULL);
	const WCHAR *clsName = L"RockPanNativeCaptureWnd";

	WNDCLASSEXW wc;
	ZeroMemory(&wc, sizeof(wc));
	wc.cbSize = sizeof(wc);
	wc.lpfnWndProc = rp_wv2_wndproc;
	wc.hInstance = hInst;
	wc.lpszClassName = clsName;
	wc.hCursor = LoadCursorW(NULL, (LPCWSTR)IDC_ARROW);
	RegisterClassExW(&wc);

	RP_CaptureState st;
	ZeroMemory(&st, sizeof(st));
	st.sessID = sessID;
	st.headless = headless ? 1 : 0;
	st.targetURL = rp_utf8_to_wide(urlUTF8);
	st.initScript = rp_utf8_to_wide(scriptUTF8);
	LPWSTR wTitle = rp_utf8_to_wide(titleUTF8);
	LPWSTR wUserData = rp_utf8_to_wide(userDataUTF8);

	if (originsUTF8 && originsUTF8[0]) {
		char *copy = _strdup(originsUTF8);
		if (copy) {
			char *tok = strtok(copy, "\n");
			while (tok && st.originCount < RP_MAX_ORIGINS) {
				if (tok[0]) {
					st.origins[st.originCount] = rp_utf8_to_wide(tok);
					if (st.origins[st.originCount]) {
						st.originCount++;
					}
				}
				tok = strtok(NULL, "\n");
			}
			free(copy);
		}
	}

	DWORD exStyle = 0;
	DWORD winStyle = WS_OVERLAPPEDWINDOW;
	int winX = CW_USEDEFAULT;
	int winY = CW_USEDEFAULT;
	int winW = 980;
	int winH = 720;
	if (st.headless) {
		exStyle = WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE;
		winStyle = WS_POPUP;
		winX = -32000;
		winY = -32000;
		winW = 1024;
		winH = 768;
	}

	HWND hwnd = CreateWindowExW(
		exStyle,
		clsName,
		wTitle ? wTitle : L"RockPan Login",
		winStyle,
		winX, winY, winW, winH,
		NULL, NULL, hInst, NULL
	);
	if (wTitle) free(wTitle);

	if (!hwnd) {
		if (wUserData) free(wUserData);
		if (st.targetURL) free(st.targetURL);
		if (st.initScript) free(st.initScript);
		for (int i = 0; i < st.originCount; i++) free(st.origins[i]);
		if (SUCCEEDED(comHr)) CoUninitialize();
		return -1;
	}

	st.hwnd = hwnd;
	SetWindowLongPtrW(hwnd, GWLP_USERDATA, (LONG_PTR)&st);
	goWV2OnReady(st.sessID, (uintptr_t)hwnd);
	if (outHWND) *outHWND = (uintptr_t)hwnd;

	RP_HandlerBase *envHandler = rp_new_handler(rp_env_completed_vtbl, RP_IID_EnvCompleted, &st);
	if (!envHandler || FAILED(rp_create_wv2_env(wUserData, (void *)envHandler))) {
		if (envHandler) rp_release(envHandler);
		DestroyWindow(hwnd);
		if (wUserData) free(wUserData);
		if (st.targetURL) free(st.targetURL);
		if (st.initScript) free(st.initScript);
		for (int i = 0; i < st.originCount; i++) free(st.origins[i]);
		if (SUCCEEDED(comHr)) CoUninitialize();
		return -2;
	}
	rp_release(envHandler);

	if (!st.headless) {
		ShowWindow(hwnd, SW_SHOW);
		UpdateWindow(hwnd);
	}

	MSG msg;
	while (GetMessageW(&msg, NULL, 0, 0) > 0) {
		TranslateMessage(&msg);
		DispatchMessageW(&msg);
	}

	if (outHWND) *outHWND = 0;
	if (wUserData) free(wUserData);
	if (st.targetURL) free(st.targetURL);
	if (st.initScript) free(st.initScript);
	for (int i = 0; i < st.originCount; i++) free(st.origins[i]);
	if (SUCCEEDED(comHr)) CoUninitialize();
	return st.initFailed ? -3 : 0;
}
*/
import "C"

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/lcq3327/rockpan/core/api"
	"github.com/lcq3327/rockpan/core/vault"
)

type nativeCaptureRuntime struct {
	mu            sync.Mutex
	qrMu          sync.Mutex
	lastQRHash    string
	spec          api.LoginHelperSpec
	hwnd          atomic.Uintptr
	ready         atomic.Bool
	credDelivered atomic.Bool
	delivered     sync.Once
	cookies       map[string]api.NativeCapturedCookie
	pendingResps  map[uintptr]*pendingRespMeta
	deliverDone   chan struct{}
}

type pendingRespMeta struct {
	uri         string
	statusCode  int
	reqHeaders  map[string]string
	respHeaders map[string]string
}

type nativeCookieBatch struct {
	sessID uintptr
	items  []api.NativeCapturedCookie
}

var (
	wv2HandleSeq atomic.Uintptr
	wv2Sessions  sync.Map // uintptr -> *nativeCaptureRuntime
	wv2Batches   sync.Map // uintptr -> *nativeCookieBatch
	wv2HdrMap    sync.Map // uintptr -> map[string]string
)

func nextWV2ID() uintptr {
	return wv2HandleSeq.Add(1)
}

func runNativeWebView2Capture(spec api.LoginHelperSpec) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	userDataDir, err := os.MkdirTemp("", "rockpan-wv2-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(userDataDir) }()

	sessID := nextWV2ID()
	rt := &nativeCaptureRuntime{
		spec:         spec,
		cookies:      make(map[string]api.NativeCapturedCookie),
		pendingResps: make(map[uintptr]*pendingRespMeta),
		deliverDone:  make(chan struct{}),
	}
	wv2Sessions.Store(sessID, rt)
	defer wv2Sessions.Delete(sessID)

	origins := spec.CaptureOrigins
	if len(origins) == 0 {
		origins = api.NativeCaptureOrigins(spec.Provider)
	}
	cTitle := C.CString(spec.Title)
	cURL := C.CString(spec.TargetURL)
	cUserData := C.CString(userDataDir)
	cScript := C.CString(buildCaptureScript(spec.Provider, spec.HeadlessQR))
	cOrigins := C.CString(strings.Join(origins, "\n"))
	defer func() {
		C.free(unsafe.Pointer(cTitle))
		C.free(unsafe.Pointer(cURL))
		C.free(unsafe.Pointer(cUserData))
		C.free(unsafe.Pointer(cScript))
		C.free(unsafe.Pointer(cOrigins))
	}()

	var headlessFlag C.int
	if spec.HeadlessQR {
		headlessFlag = 1
	}

	var hwndVal C.uintptr_t
	rc := C.rp_wv2_run(
		C.uintptr_t(sessID),
		cTitle,
		cURL,
		cUserData,
		cScript,
		cOrigins,
		headlessFlag,
		&hwndVal,
	)
	rt.hwnd.Store(uintptr(hwndVal))
	if rc != 0 {
		return errors.New("native WebView2 COM initialization failed")
	}
	return nil
}

//export goWV2OnReady
func goWV2OnReady(sessID, hwndVal C.uintptr_t) {
	if v, ok := wv2Sessions.Load(uintptr(sessID)); ok {
		rt := v.(*nativeCaptureRuntime)
		if hwndVal != 0 {
			rt.hwnd.Store(uintptr(hwndVal))
		}
		rt.ready.Store(true)
	}
}

//export goWV2BeginCookieBatch
func goWV2BeginCookieBatch(sessID C.uintptr_t) C.uintptr_t {
	bid := nextWV2ID()
	wv2Batches.Store(bid, &nativeCookieBatch{sessID: uintptr(sessID)})
	return C.uintptr_t(bid)
}

//export goWV2PushCookie
func goWV2PushCookie(batchID C.uintptr_t, name, val, domain, path *C.char, httpOnly, secure C.int) {
	v, ok := wv2Batches.Load(uintptr(batchID))
	if !ok {
		return
	}
	b := v.(*nativeCookieBatch)
	if name == nil || val == nil {
		return
	}
	c := api.NativeCapturedCookie{
		Name:     C.GoString(name),
		Value:    C.GoString(val),
		HTTPOnly: httpOnly != 0,
		Secure:   secure != 0,
	}
	if domain != nil {
		c.Domain = C.GoString(domain)
	}
	if path != nil {
		c.Path = C.GoString(path)
	}
	b.items = append(b.items, c)
}

//export goWV2EndCookieBatch
func goWV2EndCookieBatch(batchID C.uintptr_t, sourceURL *C.char) {
	v, ok := wv2Batches.LoadAndDelete(uintptr(batchID))
	if !ok {
		return
	}
	b := v.(*nativeCookieBatch)
	sv, ok := wv2Sessions.Load(b.sessID)
	if !ok {
		return
	}
	rt := sv.(*nativeCaptureRuntime)
	src := ""
	if sourceURL != nil {
		src = C.GoString(sourceURL)
	}
	rt.mergeCookiesAndCheck(b.items, src)
}

//export goWV2NewHeaderBatch
func goWV2NewHeaderBatch() C.uintptr_t {
	bid := nextWV2ID()
	wv2HdrMap.Store(bid, make(map[string]string))
	return C.uintptr_t(bid)
}

//export goWV2PushHeader
func goWV2PushHeader(batchID C.uintptr_t, name, val *C.char) {
	if name == nil || val == nil {
		return
	}
	v, ok := wv2HdrMap.Load(uintptr(batchID))
	if !ok {
		return
	}
	m := v.(map[string]string)
	k := strings.TrimSpace(C.GoString(name))
	vv := strings.TrimSpace(C.GoString(val))
	if k == "" {
		return
	}
	if prev, exists := m[k]; exists && prev != "" {
		m[k] = prev + "\n" + vv
	} else {
		m[k] = vv
	}
}

//export goWV2OnResponseHeaders
func goWV2OnResponseHeaders(sessID C.uintptr_t, uriC *C.char, statusCode C.int, reqBatch, respBatch C.uintptr_t) C.uintptr_t {
	var reqHdrs, respHdrs map[string]string
	if v, ok := wv2HdrMap.LoadAndDelete(uintptr(reqBatch)); ok {
		reqHdrs = v.(map[string]string)
	}
	if v, ok := wv2HdrMap.LoadAndDelete(uintptr(respBatch)); ok {
		respHdrs = v.(map[string]string)
	}

	sv, ok := wv2Sessions.Load(uintptr(sessID))
	if !ok {
		return 0
	}
	rt := sv.(*nativeCaptureRuntime)
	uriStr := ""
	if uriC != nil {
		uriStr = C.GoString(uriC)
	}

	rt.processEventAndCheck(api.NativeCaptureEvent{
		Provider:        rt.spec.Provider,
		SourceURL:       uriStr,
		CaptureSource:   "webview2_com_headers",
		RequestHeaders:  reqHdrs,
		ResponseHeaders: respHdrs,
		Cookies:         rt.snapshotCookies(),
	})

	if !shouldInspectResponseBody(uriStr, int(statusCode), respHdrs) {
		return 0
	}
	evID := nextWV2ID()
	rt.mu.Lock()
	rt.pendingResps[evID] = &pendingRespMeta{
		uri:         uriStr,
		statusCode:  int(statusCode),
		reqHeaders:  reqHdrs,
		respHeaders: respHdrs,
	}
	rt.mu.Unlock()
	return C.uintptr_t(evID)
}

//export goWV2OnResponseBody
func goWV2OnResponseBody(sessID, evID C.uintptr_t, data unsafe.Pointer, dataLen C.int) {
	sv, ok := wv2Sessions.Load(uintptr(sessID))
	if !ok {
		return
	}
	rt := sv.(*nativeCaptureRuntime)
	rt.mu.Lock()
	meta, exists := rt.pendingResps[uintptr(evID)]
	delete(rt.pendingResps, uintptr(evID))
	rt.mu.Unlock()
	if !exists {
		return
	}
	var bodyStr string
	if data != nil && dataLen > 0 {
		raw := C.GoBytes(data, dataLen)
		bodyStr = string(raw)
		vault.WipeBytes(raw)
	}
	if strings.TrimSpace(bodyStr) == "" {
		return
	}
	rt.processEventAndCheck(api.NativeCaptureEvent{
		Provider:        rt.spec.Provider,
		SourceURL:       meta.uri,
		CaptureSource:   "webview2_com_body",
		RequestHeaders:  meta.reqHeaders,
		ResponseHeaders: meta.respHeaders,
		ResponseBody:    bodyStr,
		Cookies:         rt.snapshotCookies(),
	})
}

//export goWV2OnWebMessage
func goWV2OnWebMessage(sessID C.uintptr_t, msgUTF8 *C.char) {
	if msgUTF8 == nil {
		return
	}
	sv, ok := wv2Sessions.Load(uintptr(sessID))
	if !ok {
		return
	}
	rt := sv.(*nativeCaptureRuntime)
	raw := []byte(C.GoString(msgUTF8))
	defer vault.WipeBytes(raw)

	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return
	}
	if ev, _ := m["event"].(string); ev == "qr_update" {
		qrDataURL, _ := m["qr_data_url"].(string)
		scanState, _ := m["scan_state"].(string)
		if !strings.HasPrefix(strings.ToLower(qrDataURL), "data:image/") || len(qrDataURL) > 384*1024 {
			return
		}
		sum := sha256.Sum256([]byte(qrDataURL + "|" + scanState))
		hashHex := hex.EncodeToString(sum[:])

		rt.qrMu.Lock()
		if hashHex == rt.lastQRHash || rt.credDelivered.Load() {
			rt.qrMu.Unlock()
			return
		}
		rt.lastQRHash = hashHex
		rt.qrMu.Unlock()

		go rt.postQRUpdate(qrDataURL, scanState)
		return
	}
	m["capture_source"] = "webview2_webmessage"
	rt.deliverRawMap(m)
}

func (rt *nativeCaptureRuntime) postQRUpdate(qrDataURL, scanState string) {
	if rt.credDelivered.Load() {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"event":       "qr_update",
		"qr_data_url": qrDataURL,
		"scan_state":  scanState,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, rt.spec.DeliverURL, bytes.NewReader(payload))
	if reqErr != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-RockPan-IPC", rt.spec.IPCKey)
	resp, doErr := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if doErr == nil {
		_ = resp.Body.Close()
	}
}

func shouldInspectResponseBody(rawURL string, statusCode int, respHdrs map[string]string) bool {
	if statusCode < 200 || statusCode >= 400 {
		return false
	}
	lowURL := strings.ToLower(rawURL)
	for _, skipExt := range []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico", ".woff", ".woff2", ".css", ".mp4"} {
		if strings.Contains(lowURL, skipExt) {
			return false
		}
	}
	for k, v := range respHdrs {
		if strings.EqualFold(k, "content-type") {
			lv := strings.ToLower(v)
			if strings.Contains(lv, "json") || strings.Contains(lv, "text/plain") || strings.Contains(lv, "javascript") {
				return true
			}
		}
	}
	for _, kw := range []string{"token", "login", "auth", "qr", "oauth", "user", "session", "exchange", "ticket"} {
		if strings.Contains(lowURL, kw) {
			return true
		}
	}
	return false
}

func (rt *nativeCaptureRuntime) snapshotCookies() []api.NativeCapturedCookie {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make([]api.NativeCapturedCookie, 0, len(rt.cookies))
	for _, c := range rt.cookies {
		out = append(out, c)
	}
	return out
}

func (rt *nativeCaptureRuntime) mergeCookiesAndCheck(items []api.NativeCapturedCookie, srcURL string) {
	if len(items) == 0 {
		return
	}
	rt.mu.Lock()
	for _, c := range items {
		k := strings.ToLower(c.Domain) + "|" + c.Name
		rt.cookies[k] = c
	}
	snap := make([]api.NativeCapturedCookie, 0, len(rt.cookies))
	for _, c := range rt.cookies {
		snap = append(snap, c)
	}
	rt.mu.Unlock()

	rt.processEventAndCheck(api.NativeCaptureEvent{
		Provider:      rt.spec.Provider,
		SourceURL:     srcURL,
		CaptureSource: "webview2_com_cookies",
		Cookies:       snap,
	})
}

func (rt *nativeCaptureRuntime) processEventAndCheck(ev api.NativeCaptureEvent) {
	addition, _, ok := api.ExtractCredentialFromNativeCapture(rt.spec.Provider, ev)
	if !ok || len(addition) == 0 {
		return
	}
	payload := map[string]any{
		"native_capture":   true,
		"capture_source":   ev.CaptureSource,
		"provider":         rt.spec.Provider,
		"source_url":       ev.SourceURL,
		"request_headers":  ev.RequestHeaders,
		"response_headers": ev.ResponseHeaders,
		"response_body":    ev.ResponseBody,
		"cookies":          ev.Cookies,
	}
	rt.deliverRawMap(payload)
}

func (rt *nativeCaptureRuntime) deliverRawMap(payload map[string]any) {
	rt.delivered.Do(func() {
		rt.credDelivered.Store(true)
		raw, err := json.Marshal(payload)
		if err != nil {
			return
		}
		go func() {
			defer vault.WipeBytes(raw)
			defer close(rt.deliverDone)

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, rt.spec.DeliverURL, bytes.NewReader(raw))
			if reqErr == nil {
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-RockPan-IPC", rt.spec.IPCKey)
				resp, doErr := (&http.Client{Timeout: 12 * time.Second}).Do(req)
				if doErr == nil {
					_ = resp.Body.Close()
				}
			}
			if h := rt.hwnd.Load(); h != 0 {
				C.rp_request_close_hwnd(C.uintptr_t(h))
			}
		}()
	})
}
