#!/usr/bin/env python3
"""SendGrid API/signed events and historical files: disposable DB, local provider only."""
from verify_confirmation_delivery import main
if __name__ == '__main__':
 main(proposal=True,rfp_archive=True,sendgrid_assets=True)
