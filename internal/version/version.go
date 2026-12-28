package version

const App = "2.0.0-beta.2"

func UserAgent() string { return "traefik-manager/" + App }
