#include <CoreFoundation/CoreFoundation.h>
#include <Security/AuthorizationDB.h>
#include <Security/AuthorizationTags.h>
#include <stdio.h>
#include <string.h>
#include "authz.h"

OSStatus authz_new(AuthorizationRef *ref, AuthorizationExternalForm *form) {
	OSStatus st = AuthorizationCreate(NULL, kAuthorizationEmptyEnvironment,
	                                  kAuthorizationFlagDefaults, ref);
	if (st != errAuthorizationSuccess)
		return st;
	return AuthorizationMakeExternalForm(*ref, form);
}

OSStatus authz_import(const AuthorizationExternalForm *form, AuthorizationRef *ref) {
	return AuthorizationCreateFromExternalForm(form, ref);
}

OSStatus authz_copy(AuthorizationRef ref, const char *right, const char *prompt,
                    int interactive, int preauthorize) {
	AuthorizationItem item = {right, 0, NULL, 0};
	AuthorizationRights rights = {1, &item};
	AuthorizationItem env_item = {kAuthorizationEnvironmentPrompt,
	                              prompt ? strlen(prompt) : 0, (void *)prompt, 0};
	AuthorizationEnvironment env = {prompt ? 1 : 0, &env_item};
	AuthorizationFlags flags = kAuthorizationFlagExtendRights;
	if (interactive)
		flags |= kAuthorizationFlagInteractionAllowed;
	if (preauthorize)
		flags |= kAuthorizationFlagPreAuthorize;
	return AuthorizationCopyRights(ref, &rights, &env, flags, NULL);
}

void authz_free(AuthorizationRef ref) {
	AuthorizationFree(ref, kAuthorizationFlagDestroyRights);
}

int authz_check_right(const char *right, char *why, int whylen) {
	CFDictionaryRef def = NULL;
	OSStatus st = AuthorizationRightGet(right, &def);
	if (st != errAuthorizationSuccess || def == NULL) {
		snprintf(why, whylen, "right is not defined (status %d)", (int)st);
		return 1;
	}

	/* Every key that decides who may pass, with the one value we accept. */
	const struct {
		CFStringRef key;
		CFTypeRef want;
	} required[] = {
		{CFSTR("class"), CFSTR("user")},
		{CFSTR("session-owner"), kCFBooleanTrue},
		{CFSTR("authenticate-user"), kCFBooleanTrue},
		{CFSTR("allow-root"), kCFBooleanFalse},
		{CFSTR("shared"), kCFBooleanFalse},
	};
	const int n = sizeof(required) / sizeof(required[0]);
	int bad = 0;
	for (int i = 0; i < n && !bad; i++) {
		CFTypeRef got = CFDictionaryGetValue(def, required[i].key);
		if (got == NULL || !CFEqual(got, required[i].want)) {
			char key[64] = "?";
			CFStringGetCString(required[i].key, key, sizeof key, kCFStringEncodingUTF8);
			snprintf(why, whylen, "key %s is missing or wrong", key);
			bad = 1;
		}
	}
	if (!bad) {
		int zero = 0;
		CFNumberRef want = CFNumberCreate(NULL, kCFNumberIntType, &zero);
		CFTypeRef got = CFDictionaryGetValue(def, CFSTR("timeout"));
		if (got == NULL || !CFEqual(got, want)) {
			snprintf(why, whylen, "timeout is not 0, so credentials could be reused");
			bad = 1;
		}
		CFRelease(want);
	}
	/* Refuse keys we don't know: "group" or "rule" would widen who passes. */
	if (!bad) {
		CFIndex count = CFDictionaryGetCount(def);
		CFStringRef keys[32];
		if (count > 32) {
			snprintf(why, whylen, "too many keys");
			bad = 1;
		} else {
			CFDictionaryGetKeysAndValues(def, (const void **)keys, NULL);
		}
		const CFStringRef known[] = {
			CFSTR("class"), CFSTR("session-owner"), CFSTR("authenticate-user"),
			CFSTR("allow-root"), CFSTR("shared"), CFSTR("timeout"),
			CFSTR("comment"), CFSTR("created"), CFSTR("modified"),
			CFSTR("version"), CFSTR("tries"),
			/* authd records who wrote the right. */
			CFSTR("identifier"), CFSTR("requirement"),
		};
		for (CFIndex i = 0; i < count && !bad; i++) {
			int ok = 0;
			for (size_t j = 0; j < sizeof(known) / sizeof(known[0]); j++)
				ok |= CFEqual(keys[i], known[j]);
			if (!ok) {
				char key[64] = "?";
				CFStringGetCString(keys[i], key, sizeof key, kCFStringEncodingUTF8);
				snprintf(why, whylen, "unexpected key %s", key);
				bad = 1;
			}
		}
	}
	CFRelease(def);
	return bad;
}
