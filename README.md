# GoPanel

GoPanel is a minimal server management panel written in Go. It is designed to support LEMP (Linux, Nginx, MySQL/MariaDB, PHP) stacks and provides a streamlined solution for managing servers.

![The dashboard, with system load, disk and memory use](docs/screenshots/dashboard.png)

| Sites | Redirects | Logs |
| --- | --- | --- |
| ![The settings of a site](docs/screenshots/sites.png) | ![A list of redirects](docs/screenshots/redirects.png) | ![A site's access log](docs/screenshots/logs.png) |

## Features

- **Minimal Authentication Flow**: Very simple secure access with OTP only to ensure that only authorized users can manage the server.
- **Simple API Framework**: Provides a straightforward API for integration and automation.
- **Sites**: Create and edit Nginx sites. Every change is checked with `nginx -t` and undone if Nginx rejects it. Configs you wrote yourself are left alone. On sites that certbot extended you can still change the root directory and PHP version; the rest of the file stays as it is.
- **Redirects**: Send old paths to new URLs, for one domain or all of them.
- **File Manager**: Browse, edit, upload, compress and extract files.
- **Crons**: Schedule commands, and turn them on or off. Jobs are kept in `/etc/cron.d/gopanel`; other crontabs are left alone.
- **Server**: See whether Nginx, PHP-FPM, MariaDB and cron are running, and restart them. Broken Nginx and PHP configs are caught first.
- **Logs**: Read, filter and follow the Nginx, PHP-FPM, MariaDB and system logs.
- **EmbedFS**: The entire panel operates from a single binary, simplifying deployment and management.

## Getting Started

### Prerequisites

- [Go](https://golang.org/dl/) (version 1.23 or higher) installed on your system. (Only for building)
- Access to a server running a LEMP stack.

### Installation

1. **Clone the Repository**:

    ```bash
    git clone https://github.com/xaymup/gopanel.git
    cd gopanel
    ```

2. **Build the Binary**:

    ```bash
    go build -o gopanel ./cmd/gopanel
    ```

3. **Run GoPanel**:

    ```bash
    sudo ./gopanel
    ```

### Development

Run the tests, or run the panel with templates loaded from `./web` on every request:

```bash
go test ./...
sudo go run ./cmd/gopanel -development
```

### Usage

1. Access the Panel: Open your web browser and navigate to http://localhost:8888.

2. Authenticate: On the first visit, scan the QR code with your 2FA authenticator. After that, log in with its codes. The secret is stored in `/etc/gopanel`; delete that file to set up a new authenticator.

#### Remote servers

The panel runs as root and listens on `127.0.0.1` only. To reach it on a remote server, use an SSH tunnel and open http://localhost:8888 on your own machine:

```bash
ssh -L 8888:localhost:8888 user@your-server
```

Use `-addr` to listen elsewhere, for example `-addr 0.0.0.0:8888`. GoPanel doesn't serve HTTPS itself, so only do this on a network you trust. Finish the setup first: until then, whoever opens the panel can claim it.

### Contributing

If you would like to contribute to GoPanel, please follow these steps:

1. Fork the repository.
2. Create a new branch (git checkout -b feature-branch).
3. Make your changes and commit them (git commit -am 'Add new feature').
4. Push to the branch (git push origin feature-branch).
5. Create a new Pull Request.

### License

GoPanel is licensed under the MIT License. See the LICENSE file for more information.

### Contact

For any questions or support, please reach out to hi@xaymup.me.
