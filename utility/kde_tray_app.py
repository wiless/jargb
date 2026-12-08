#!/usr/bin/env python3
"""Executable entrypoint for the jargb KDE System Tray utility."""

import sys

from jargb_tray.tray_app import main

if __name__ == "__main__":
    sys.exit(main())
