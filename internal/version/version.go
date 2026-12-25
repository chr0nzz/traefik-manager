package version

const App = "2.0.0-beta.1"

func UserAgent() string { return "traefik-manager/" + App }
