#include <stdint.h>

typedef struct RSTap RSTap;
typedef struct {
    int kind, x, y, dx, dy, code, down;
} RSMotion;

enum { RSMove, RSButton, RSKey, RSScroll, RSToggle, RSCapsLock };
enum { RSPass, RSConsume, RSEnter, RSLeave, RSFail };
enum { RSTapStopped, RSTapRunning, RSCursorError };

int rsInputPermission(void);
int rsSessionAvailable(void);
RSTap *rsOpenTap(uintptr_t router);
int rsRunTap(RSTap *tap);
void rsCloseTap(RSTap *tap);
