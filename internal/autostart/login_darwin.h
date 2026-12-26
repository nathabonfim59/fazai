#ifndef FZ_AUTOSTART_H
#define FZ_AUTOSTART_H

// Functions returning char * give NULL, or a message to free.
int fz_login_bundled(void);
// SMAppServiceStatus of this app.
int fz_login_status(void);
char *fz_login_register(void);
char *fz_login_unregister(void);
void fz_login_settings(void);

#endif
