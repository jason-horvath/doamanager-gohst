#!/usr/bin/env python3
"""Run the shared real-source harness for the complete Campaign Contacts workflow."""
import os,runpy
from pathlib import Path
os.environ['DOA_CONTACTS_ONLY']='1'
runpy.run_path(str(Path(__file__).with_name('verify_rfp_real_data.py')),run_name='__main__')
