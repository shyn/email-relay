# EmailRelay

Email relay service built with Go.

## Quick Start

### Configuration

1. Copy the example configuration file:
   ```bash
   cp config.example.yaml config.yaml
   ```

2. Edit `config.yaml` and update the following values:
   - `auth.users[].password` - Set a secure password for SMTP authentication
   - `admin.password` - Set a secure password for admin interface
   - `upstream.providers` - Configure your upstream SMTP providers

### Running

```bash
# Build the application
go build -o emailrelay ./cmd/main.go

# Run the application
./emailrelay
```

The service will start:
- SMTP server on port `2525`
- HTTP admin interface on port `8080`

## Configuration

See `config.example.yaml` for a complete configuration template with all available options.

### Key Configuration Options

- **Server**: SMTP and HTTP server settings
- **Auth**: Authentication for incoming SMTP connections
- **Database**: SQLite database path
- **Upstream**: Upstream SMTP provider configuration with retry and circuit breaker settings
- **Admin**: Admin interface credentials

## Development

### Running Tests

```bash
go test ./...
```

### SMTP Testing

Use the included test scripts:

```bash
# Make the script executable
chmod +x test_smtp.sh

# Run the test
./test_smtp.sh
```

Check the admin dashboard at `http://localhost:8080` to verify email delivery.

## License

This project is licensed under the MIT License.
