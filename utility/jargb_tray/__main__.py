"""Allow launching via `python3 -m jargb_tray` from the `utility/` directory."""

import sys

from .tray_app import main

if __name__ == "__main__":
    sys.exit(main())
