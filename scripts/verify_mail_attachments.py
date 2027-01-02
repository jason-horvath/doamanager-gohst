#!/usr/bin/env python3
"""Outgoing email exact attachment workflow: disposable DB/local transports only."""
from verify_confirmation_delivery import main
if __name__ == '__main__':
 main(proposal=True,rfp_archive=True,mail_attachments=True)
