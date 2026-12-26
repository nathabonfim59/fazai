// Code generated from WebView2.idl of the WebView2 SDK 1.0.4443.33 (BSD-3-Clause). DO NOT EDIT.

//go:build windows

package webview

import "golang.org/x/sys/windows"

// Places of methods in their interfaces' tables.
const (
	wvEnvironmentCreateCoreWebView2Controller = 3
	wvEnvironmentCreateWebResourceResponse    = 4

	wvEnvironment10CreateCoreWebView2ControllerOptions     = 20
	wvEnvironment10CreateCoreWebView2ControllerWithOptions = 21

	wvControllerOptionsPutProfileName            = 4
	wvControllerOptionsPutIsInPrivateModeEnabled = 6

	wvControllerPutIsVisible                      = 4
	wvControllerPutBounds                         = 6
	wvControllerMoveFocus                         = 12
	wvControllerAddGotFocus                       = 15
	wvControllerAddAcceleratorKeyPressed          = 19
	wvControllerNotifyParentWindowPositionChanged = 23
	wvControllerClose                             = 24
	wvControllerGetCoreWebView2                   = 25

	wvController2PutDefaultBackgroundColor = 27

	wvController4PutAllowExternalDrop = 37

	wvCoreGetSettings                         = 3
	wvCoreNavigate                            = 5
	wvCoreAddNavigationStarting               = 7
	wvCoreAddNavigationCompleted              = 15
	wvCoreAddFrameNavigationStarting          = 17
	wvCoreAddPermissionRequested              = 23
	wvCoreAddProcessFailed                    = 25
	wvCoreAddScriptToExecuteOnDocumentCreated = 27
	wvCoreExecuteScript                       = 29
	wvCorePostWebMessageAsString              = 33
	wvCoreAddWebMessageReceived               = 34
	wvCoreCallDevToolsProtocolMethod          = 36
	wvCoreGetBrowserProcessId                 = 37
	wvCoreAddNewWindowRequested               = 44
	wvCoreAddWebResourceRequested             = 55

	wvV13GetProfile = 105

	wvProfilePutPreferredColorScheme = 9

	wvV4AddDownloadStarting = 75

	wvV10AddBasicAuthenticationRequested = 97

	wvV18AddLaunchingExternalUriScheme = 117

	wvV22AddWebResourceRequestedFilterWithRequestSourceKinds = 123

	wvV24AddNotificationReceived = 126

	wvV25AddSaveAsUIShowing = 128

	wvSettings9PutIsWebMessageEnabled              = 6
	wvSettings9PutAreDefaultScriptDialogsEnabled   = 8
	wvSettings9PutIsStatusBarEnabled               = 10
	wvSettings9PutAreDevToolsEnabled               = 12
	wvSettings9PutAreDefaultContextMenusEnabled    = 14
	wvSettings9PutAreHostObjectsAllowed            = 16
	wvSettings9PutIsZoomControlEnabled             = 18
	wvSettings9PutIsBuiltInErrorPageEnabled        = 20
	wvSettings9PutAreBrowserAcceleratorKeysEnabled = 24
	wvSettings9PutIsPasswordAutosaveEnabled        = 26
	wvSettings9PutIsGeneralAutofillEnabled         = 28
	wvSettings9PutIsPinchZoomEnabled               = 30
	wvSettings9PutIsSwipeNavigationEnabled         = 32
	wvSettings9PutIsReputationCheckingRequired     = 36
	wvSettings9PutIsNonClientRegionSupportEnabled  = 38

	wvNavigationStartingGetUri          = 3
	wvNavigationStartingPutCancel       = 8
	wvNavigationStartingGetNavigationId = 9

	wvNavigationCompletedGetIsSuccess      = 3
	wvNavigationCompletedGetWebErrorStatus = 4
	wvNavigationCompletedGetNavigationId   = 5

	wvPermissionRequestedPutState = 7

	wvProcessFailedGetProcessFailedKind = 3

	wvWebMessageReceivedGetSource                = 3
	wvWebMessageReceivedTryGetWebMessageAsString = 5

	wvNewWindowRequestedPutHandled = 6

	wvDownloadStartingPutCancel  = 5
	wvDownloadStartingPutHandled = 9

	wvBasicAuthenticationRequestedPutCancel = 7

	wvLaunchingExternalUriSchemePutCancel = 7

	wvNotificationReceivedPutHandled = 5

	wvSaveAsUIShowingPutCancel = 4

	wvWebResourceRequestedGetRequest  = 3
	wvWebResourceRequestedPutResponse = 5
	wvWebResourceRequestedGetDeferral = 6

	wvWebResourceRequestGetUri    = 3
	wvWebResourceRequestGetMethod = 5

	wvDeferralComplete = 3

	wvAcceleratorKeyPressedGetKeyEventKind      = 3
	wvAcceleratorKeyPressedGetVirtualKey        = 4
	wvAcceleratorKeyPressedGetPhysicalKeyStatus = 6
	wvAcceleratorKeyPressedPutHandled           = 8
)

// Interfaces asked for, and those fazai answers for.
var (
	iidEnvironment10                                       = windows.GUID{Data1: 0xee0eb9df, Data2: 0x6f12, Data3: 0x46ce, Data4: [8]byte{0xb5, 0x3f, 0x3f, 0x47, 0xb9, 0xc9, 0x28, 0xe0}}
	iidController2                                         = windows.GUID{Data1: 0xc979903e, Data2: 0xd4ca, Data3: 0x4228, Data4: [8]byte{0x92, 0xeb, 0x47, 0xee, 0x3f, 0xa9, 0x6e, 0xab}}
	iidController4                                         = windows.GUID{Data1: 0x97d418d5, Data2: 0xa426, Data3: 0x4e49, Data4: [8]byte{0xa1, 0x51, 0xe1, 0xa1, 0x0f, 0x32, 0x7d, 0x9e}}
	iidV13                                                 = windows.GUID{Data1: 0xf75f09a8, Data2: 0x667e, Data3: 0x4983, Data4: [8]byte{0x88, 0xd6, 0xc8, 0x77, 0x3f, 0x31, 0x5e, 0x84}}
	iidV4                                                  = windows.GUID{Data1: 0x20d02d59, Data2: 0x6df2, Data3: 0x42dc, Data4: [8]byte{0xbd, 0x06, 0xf9, 0x8a, 0x69, 0x4b, 0x13, 0x02}}
	iidV10                                                 = windows.GUID{Data1: 0xb1690564, Data2: 0x6f5a, Data3: 0x4983, Data4: [8]byte{0x8e, 0x48, 0x31, 0xd1, 0x14, 0x3f, 0xec, 0xdb}}
	iidV18                                                 = windows.GUID{Data1: 0x7a626017, Data2: 0x28be, Data3: 0x49b2, Data4: [8]byte{0xb8, 0x65, 0x3b, 0xa2, 0xb3, 0x52, 0x2d, 0x90}}
	iidV22                                                 = windows.GUID{Data1: 0xdb75dfc7, Data2: 0xa857, Data3: 0x4632, Data4: [8]byte{0xa3, 0x98, 0x69, 0x69, 0xdd, 0xe2, 0x6c, 0x0a}}
	iidV24                                                 = windows.GUID{Data1: 0x39a7ad55, Data2: 0x4287, Data3: 0x5cc1, Data4: [8]byte{0x88, 0xa1, 0xc6, 0xf4, 0x58, 0x59, 0x38, 0x24}}
	iidV25                                                 = windows.GUID{Data1: 0xb5a86092, Data2: 0xdf50, Data3: 0x5b4f, Data4: [8]byte{0xa1, 0x7b, 0x6c, 0x8f, 0x8b, 0x40, 0xb7, 0x71}}
	iidSettings9                                           = windows.GUID{Data1: 0x0528a73b, Data2: 0xe92d, Data3: 0x49f4, Data4: [8]byte{0x92, 0x7a, 0xe5, 0x47, 0xdd, 0xda, 0xa3, 0x7d}}
	iidEnvironmentOptions                                  = windows.GUID{Data1: 0x2fde08a8, Data2: 0x1e9a, Data3: 0x4766, Data4: [8]byte{0x8c, 0x05, 0x95, 0xa9, 0xce, 0xb9, 0xd1, 0xc5}}
	iidEnvironmentOptions2                                 = windows.GUID{Data1: 0xff85c98a, Data2: 0x1ba7, Data3: 0x4a6b, Data4: [8]byte{0x90, 0xc8, 0x2b, 0x75, 0x2c, 0x89, 0xe9, 0xe2}}
	iidEnvironmentOptions3                                 = windows.GUID{Data1: 0x4a5c436e, Data2: 0xa9e3, Data3: 0x4a2e, Data4: [8]byte{0x89, 0xc3, 0x91, 0x0d, 0x35, 0x13, 0xf5, 0xcc}}
	iidEnvironmentOptions4                                 = windows.GUID{Data1: 0xac52d13f, Data2: 0x0d38, Data3: 0x475a, Data4: [8]byte{0x9d, 0xca, 0x87, 0x65, 0x80, 0xd6, 0x79, 0x3e}}
	iidEnvironmentOptions5                                 = windows.GUID{Data1: 0x0ae35d64, Data2: 0xc47f, Data3: 0x4464, Data4: [8]byte{0x81, 0x4e, 0x25, 0x9c, 0x34, 0x5d, 0x15, 0x01}}
	iidEnvironmentOptions6                                 = windows.GUID{Data1: 0x57d29cc3, Data2: 0xc84f, Data3: 0x42a0, Data4: [8]byte{0xb0, 0xe2, 0xef, 0xfb, 0xd5, 0xe1, 0x79, 0xde}}
	iidCustomSchemeRegistration                            = windows.GUID{Data1: 0xd60ac92c, Data2: 0x37a6, Data3: 0x4b26, Data4: [8]byte{0xa3, 0x9e, 0x95, 0xcf, 0xe5, 0x90, 0x47, 0xbb}}
	iidCallDevToolsProtocolMethodCompletedHandler          = windows.GUID{Data1: 0x5c4889f0, Data2: 0x5ef6, Data3: 0x4c5a, Data4: [8]byte{0x95, 0x2c, 0xd8, 0xf1, 0xb9, 0x2d, 0x05, 0x74}}
	iidCreateCoreWebView2EnvironmentCompletedHandler       = windows.GUID{Data1: 0x4e8a3389, Data2: 0xc9d8, Data3: 0x4bd2, Data4: [8]byte{0xb6, 0xb5, 0x12, 0x4f, 0xee, 0x6c, 0xc1, 0x4d}}
	iidCreateCoreWebView2ControllerCompletedHandler        = windows.GUID{Data1: 0x6c4819f3, Data2: 0xc9b7, Data3: 0x4260, Data4: [8]byte{0x81, 0x27, 0xc9, 0xf5, 0xbd, 0xe7, 0xf6, 0x8c}}
	iidAddScriptToExecuteOnDocumentCreatedCompletedHandler = windows.GUID{Data1: 0xb99369f3, Data2: 0x9b11, Data3: 0x47b5, Data4: [8]byte{0xbc, 0x6f, 0x8e, 0x78, 0x95, 0xfc, 0xea, 0x17}}
	iidExecuteScriptCompletedHandler                       = windows.GUID{Data1: 0x49511172, Data2: 0xcc67, Data3: 0x4bca, Data4: [8]byte{0x99, 0x23, 0x13, 0x71, 0x12, 0xf4, 0xc4, 0xcc}}
	iidFocusChangedHandler                                 = windows.GUID{Data1: 0x05ea24bd, Data2: 0x6452, Data3: 0x4926, Data4: [8]byte{0x90, 0x14, 0x4b, 0x82, 0xb4, 0x98, 0x13, 0x5d}}
	iidAcceleratorKeyPressedHandler                        = windows.GUID{Data1: 0xb29c7e28, Data2: 0xfa79, Data3: 0x41a8, Data4: [8]byte{0x8e, 0x44, 0x65, 0x81, 0x1c, 0x76, 0xdc, 0xb2}}
	iidNavigationStartingHandler                           = windows.GUID{Data1: 0x9adbe429, Data2: 0xf36d, Data3: 0x432b, Data4: [8]byte{0x9d, 0xdc, 0xf8, 0x88, 0x1f, 0xbd, 0x76, 0xe3}}
	iidNavigationCompletedHandler                          = windows.GUID{Data1: 0xd33a35bf, Data2: 0x1c49, Data3: 0x4f98, Data4: [8]byte{0x93, 0xab, 0x00, 0x6e, 0x05, 0x33, 0xfe, 0x1c}}
	iidPermissionRequestedHandler                          = windows.GUID{Data1: 0x15e1c6a3, Data2: 0xc72a, Data3: 0x4df3, Data4: [8]byte{0x91, 0xd7, 0xd0, 0x97, 0xfb, 0xec, 0x6b, 0xfd}}
	iidProcessFailedHandler                                = windows.GUID{Data1: 0x79e0aea4, Data2: 0x990b, Data3: 0x42d9, Data4: [8]byte{0xaa, 0x1d, 0x0f, 0xcc, 0x2e, 0x5b, 0xc7, 0xf1}}
	iidWebMessageReceivedHandler                           = windows.GUID{Data1: 0x57213f19, Data2: 0x00e6, Data3: 0x49fa, Data4: [8]byte{0x8e, 0x07, 0x89, 0x8e, 0xa0, 0x1e, 0xcb, 0xd2}}
	iidNewWindowRequestedHandler                           = windows.GUID{Data1: 0xd4c185fe, Data2: 0xc81c, Data3: 0x4989, Data4: [8]byte{0x97, 0xaf, 0x2d, 0x3f, 0xa7, 0xab, 0x56, 0x51}}
	iidWebResourceRequestedHandler                         = windows.GUID{Data1: 0xab00b74c, Data2: 0x15f1, Data3: 0x4646, Data4: [8]byte{0x80, 0xe8, 0xe7, 0x63, 0x41, 0xd2, 0x5d, 0x71}}
	iidDownloadStartingHandler                             = windows.GUID{Data1: 0xefedc989, Data2: 0xc396, Data3: 0x41ca, Data4: [8]byte{0x83, 0xf7, 0x07, 0xf8, 0x45, 0xa5, 0x57, 0x24}}
	iidBasicAuthenticationRequestedHandler                 = windows.GUID{Data1: 0x58b4d6c2, Data2: 0x18d4, Data3: 0x497e, Data4: [8]byte{0xb3, 0x9b, 0x9a, 0x96, 0x53, 0x3f, 0xa2, 0x78}}
	iidLaunchingExternalUriSchemeHandler                   = windows.GUID{Data1: 0x74f712e0, Data2: 0x8165, Data3: 0x43a9, Data4: [8]byte{0xa1, 0x3f, 0x0c, 0xce, 0x59, 0x7e, 0x75, 0xdf}}
	iidNotificationReceivedHandler                         = windows.GUID{Data1: 0x89c5d598, Data2: 0x8788, Data3: 0x423b, Data4: [8]byte{0xbe, 0x97, 0xe6, 0xe0, 0x1c, 0x0f, 0x9e, 0xe3}}
	iidSaveAsUIShowingHandler                              = windows.GUID{Data1: 0x6baa177e, Data2: 0x3a2e, Data3: 0x5ccf, Data4: [8]byte{0x9a, 0x13, 0xfa, 0xd6, 0x76, 0xcd, 0x05, 0x22}}
)
