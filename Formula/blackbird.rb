# The Homebrew formula "blackbird": a formula, not a cask, that lives in this repository (Formula/) and builds the
# program from source with a pinned Go declared as a resource. Released as v0.2.0.
#
# The two top-level lines that name the release archive (url and sha256) are written after the archive exists:
# the archive cannot hold its own checksum, so release archives leave Formula/ out. Homebrew reads the version
# from the archive's name. Homebrew ran this recipe in tests before the release, from a local tap and a local archive.
#
# A formula cannot write in the user's home folder, so it installs the program only. The user then runs
# `blackbird hats setup`, which is what caveats says. Caveats also says how to tell two copies apart.
class Blackbird < Formula
  desc "Separate browser identities (hats) for Chrome on macOS"
  homepage "https://github.com/Critical-Zero-Trust/blackbird"
  url "https://github.com/Critical-Zero-Trust/blackbird/releases/download/v0.2.0/blAckbIrd_hats-v0.2.0.tar.gz"
  sha256 "6ff68064d6c8f2c8408e061067c5e275bf35c4f07d3ed6810d475dcb4c97b8f0"
  license "Apache-2.0"

  depends_on macos: :ventura

  # The pinned Go that builds the program. It is a build-time resource and is not installed.
  resource "go" do
    on_arm do
      url "https://go.dev/dl/go1.27.5.darwin-arm64.tar.gz"
      sha256 "fc3e42ad253316ca380b8c79650e5949a2070035240bcba14020400eef19d2b0"
    end
    on_intel do
      url "https://go.dev/dl/go1.27.5.darwin-amd64.tar.gz"
      sha256 "830cfc7aa9cac957f03908131bee2a0e0e5d5b22f1596e2b5dcdd8740e1ee597"
    end
  end

  def install
    goroot = buildpath/"pinned-go"
    goroot.install resource("go")

    ENV["GOROOT"] = goroot
    ENV["GOPATH"] = buildpath/"gopath"
    ENV["GOCACHE"] = buildpath/"gocache"
    ENV["GOFLAGS"] = "-modcacherw"
    ENV["GOTOOLCHAIN"] = "local"
    ENV["CGO_ENABLED"] = "0"
    ENV["GOFIPS140"] = "certified"

    system goroot/"bin/go", "build", "-trimpath", "-o", bin/"blackbird", "./cmd/blackbird"
  end

  def caveats
    <<~EOS
      Create your first hats with:
        blackbird hats setup

      If you also installed blackbird with install.sh, two copies exist. To see which one runs:
        type -a blackbird
      The first one listed runs. To remove the install.sh copy, run this in its source folder
      (add the same --bin DIR if you used one when you installed it):
        ./install.sh --uninstall [--bin DIR]
    EOS
  end

  test do
    assert_match(/\S/, shell_output("#{bin}/blackbird version"))
    shell_output("#{bin}/blackbird no-such-word 2>&1", 2)
  end
end
