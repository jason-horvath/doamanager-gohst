#!/usr/bin/env python3
"""Proposal queue and safe retry acceptance, isolated DB and local TLS SMTP only."""
from verify_confirmation_delivery import main
if __name__ == '__main__':
 main(proposal=True)
