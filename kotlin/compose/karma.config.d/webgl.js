// Compose draws with WebGL, and headless Chrome has none without being asked.
config.set({
    browsers: ['ChromeHeadlessWebGL'],
    customLaunchers: {
        ChromeHeadlessWebGL: {
            base: 'ChromeHeadless',
            flags: ['--use-angle=swiftshader', '--enable-unsafe-swiftshader', '--ignore-gpu-blocklist'],
        },
    },
    client: { mocha: { timeout: 30000 } },
})
