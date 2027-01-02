#!/usr/bin/env python3
"""Run vendor-note preservation and the connected RFP/browser verification."""
import os,runpy
from pathlib import Path
os.environ['DOA_VENDOR_NOTES_ONLY']='1'
runpy.run_path(str(Path(__file__).with_name('verify_rfp_real_data.py')),run_name='__main__')
