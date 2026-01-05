#!/bin/bash
# Email Relay SMTP Test Script
# Tests the SMTP server with a proper email format

HOST="${1:-localhost}"
PORT="${2:-2525}"

# Generate unique ID for this test
UNIQUE_ID="$(date +%s)-$$"
CURRENT_DATE="$(date -R)"

echo "Testing SMTP server at $HOST:$PORT"
echo "=================================="

# Send a properly formatted test email using netcat
{
    sleep 0.5
    echo "EHLO testclient"
    sleep 0.3
    echo "MAIL FROM:<sender@example.com>"
    sleep 0.3
    echo "RCPT TO:<recipient@example.com>"
    sleep 0.3
    echo "DATA"
    sleep 0.3
    cat << EOF
From: sender@example.com
To: recipient@example.com
Subject: Test Email from Email Relay
Date: $CURRENT_DATE
Message-ID: <test-$UNIQUE_ID@example.com>
Content-Type: text/plain; charset=utf-8

This is a test email sent through the Email Relay service.

Test ID: $UNIQUE_ID

Best regards,
Test Script
EOF
    echo "."
    sleep 0.3
    echo "QUIT"
} | nc -c $HOST $PORT

echo ""
echo "=================================="
echo "Test completed. Check the server logs and admin dashboard."
echo "Dashboard: http://localhost:8080 (admin/admin123)"

