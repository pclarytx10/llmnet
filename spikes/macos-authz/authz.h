#include <Security/Authorization.h>

OSStatus authz_new(AuthorizationRef *ref, AuthorizationExternalForm *form);
OSStatus authz_import(const AuthorizationExternalForm *form, AuthorizationRef *ref);
OSStatus authz_copy(AuthorizationRef ref, const char *right, const char *prompt,
                    int interactive, int preauthorize);
void authz_free(AuthorizationRef ref);
/* Returns 0 if the right is defined exactly as required; otherwise writes why. */
int authz_check_right(const char *right, char *why, int whylen);
