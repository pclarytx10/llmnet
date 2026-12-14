#include <Security/Authorization.h>

OSStatus llmnet_authz_new(AuthorizationRef *ref, AuthorizationExternalForm *form);
OSStatus llmnet_authz_import(const AuthorizationExternalForm *form, AuthorizationRef *ref);
OSStatus llmnet_authz_copy(AuthorizationRef ref, const char *right, const char *prompt);
void llmnet_authz_free(AuthorizationRef ref);
/* Returns 0 if the right is defined exactly as required; otherwise writes why. */
int llmnet_authz_check_right(const char *right, char *why, int whylen);
