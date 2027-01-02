#!/usr/bin/env python3
"""Shared RFP delivery and immutable source mail archive; disposable DB/local TLS only."""
from verify_confirmation_delivery import main
if __name__ == '__main__':
 main(proposal=True,rfp_archive=True)
