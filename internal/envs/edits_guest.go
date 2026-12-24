package envs

// editsScript is the machine's end of edits.go. Perl is in every base disk (Debian's git and build-essential need
// it), so machines made before this get it too. It reads records from stdin (editTree.record) and wakes watchers.
//
// Changes made inside reach the folder here as well, and come back as records; their watchers heard of them
// already. So the script watches the same folders and remembers the modification time of what changed in here:
// a record that says nothing newer is dropped.
const editsScript = `use strict; use warnings;
use Errno (); use Fcntl; use POSIX (); use Time::HiRes ();
my ($top, $skip) = @ARGV;
chdir $top or die "$top: $!";
my %skip = map { $_ => 1 } split m{/}, $skip;
# there is no inotify module in Debian's perl; these are the x86_64 calls
use constant { ADD_WATCH => 254, INIT1 => 294, STATX => 332, NONBLOCK => 2048,
  ATTRIB => 4, GONE => 0x40 | 0x200, IGNORED => 0x8000, ISDIR => 0x40000000, MADE => 0x100 | 0x80,
  MASK => 0x2 | 0x4 | 0x40 | 0x80 | 0x100 | 0x200 | 0x01000000 | 0x04000000 };
my $in = syscall(INIT1, NONBLOCK);
my (%dir, %seen, %again, %looked);
sub now { Time::HiRes::clock_gettime(Time::HiRes::CLOCK_MONOTONIC()) }
# the modification time in nanoseconds as it is on this computer's side now, not as the kernel in here remembers it
# (it does for a second); 0 for a folder, -1 when it is gone. A file replaced by another has no links left.
sub state_of {
  my $path = $_[0];
  my $b = "\0" x 256;
  return -1 if syscall(STATX, -100, $path, 0x2100, 0x7ff, $b) < 0; # not through a link, FORCE_SYNC
  my ($links, $mode) = (unpack('x16 L', $b), unpack('x28 S', $b));
  return -1 if !$links;
  return 0 if POSIX::S_ISDIR($mode);
  my ($sec, $ns) = unpack 'x112 q L', $b;
  return $sec * 1_000_000_000 + $ns;
}
sub remember { $seen{$_[0]} = [state_of($_[0]), now()] }

sub watch {
  my ($d, $new) = @_;
  return if $in < 0;
  my $path = $d; # syscall wants a string it may write to
  my $wd = syscall(ADD_WATCH, $in, $path, MASK);
  $dir{$wd} = $d if $wd >= 0;
  return unless $new; # made inside: what is in it already is ours too
  opendir my $h, $d or return;
  for my $n (grep { $_ ne '.' && $_ ne '..' } readdir $h) {
    my $p = "$d/$n";
    remember($p);
    watch($p, 1) if $seen{$p}[0] == 0 && !-l $p && !$skip{$n};
  }
}

# what happened inside since the last look; $signal is the path that was just woken, whose event is our own. It must
# not count as known: the computer may have changed the file again since.
sub own_events {
  my $signal = $_[0];
  return if $in < 0;
  while (POSIX::read($in, my $b, 65536)) {
    while (length $b >= 16) {
      my ($wd, $mask, undef, $len) = unpack 'iIII', $b;
      my $n = unpack 'Z*', substr $b, 16, $len;
      substr($b, 0, 16 + $len) = '';
      if ($mask & IGNORED) { delete $dir{$wd}; next }
      next if $n eq '' || !defined $dir{$wd};
      my $p = $dir{$wd} eq '.' ? $n : "$dir{$wd}/$n";
      next if defined $signal && $p eq $signal && !($mask & (MADE | GONE));
      remember($p);
      watch($p, 1) if $mask & ISDIR && $mask & MADE && !$skip{$n};
    }
  }
}

# The signal for a file is a write of no bytes through io_uring: the kernel in here reports it to watchers as a
# modification, and nothing of it reaches the file or the computer. (An ordinary write of no bytes is not reported.)
# One request at a time in a ring of one; perl has no pointers, so memory is written by reading from a pipe.
my ($ring, $sq, $cq, $sqe, @off, $count);
pipe(my $pr, my $pw) or die "pipe: $!";
sub poke { syswrite $pw, $_[1]; syscall(0, fileno $pr, $_[0], length $_[1]) }
sub peek { unpack 'l', unpack 'P4', pack 'Q', $_[0] }
sub ring {
  my $params = "\0" x 120;
  my $fd = syscall(425, 1, $params);
  return if $fd < 0;
  my ($sq_tail, $cq_head, $cqes) = (unpack('x44 L', $params), unpack('x80 L', $params), unpack('x100 L', $params));
  # shared, and in the low 2 GiB: syscall gives back 32 bits
  ($sq, $cq, $sqe) = map { syscall(9, 0, 4096, 3, 0x41, $fd, $_) } 0, 0x8000000, 0x10000000;
  return if grep { $_ <= 0 } $sq, $cq, $sqe;
  @off = ($sq_tail, $cq_head, $cqes);
  $count = 0;
  poke($sq + unpack('x64 L', $params), pack 'L', 0);
  $ring = $fd;
}
sub modified {
  my $f = $_[0];
  poke($sqe, pack 'CCSlQQLLQx24', 23, 0, 0, fileno $f, 0, $sqe, 0, 0, 0);
  poke($sq + $off[0], pack 'L', ++$count);
  return 0 if syscall(426, $ring, 1, 1, 1, 0, 0) != 1;
  my $res = peek($cq + $off[2] + 16 * (($count - 1) % 2) + 8);
  poke($cq + $off[1], pack 'L', $count);
  return $res == 0;
}
ring();

# Folders, links and programs (one that is open for writing cannot be run) get their owner set to the one they
# have, never through a link. A setuid bit would be lost, so not on those.
sub wake {
  my @s = lstat $_[0] or return;
  if (POSIX::S_ISREG($s[2]) && !($s[2] & 0111) && sysopen my $f, $_[0], O_WRONLY | O_NOFOLLOW | O_NONBLOCK) {
    return if defined $ring && modified($f);
  }
  POSIX::lchown($s[4], -1, $_[0]) if POSIX::S_ISDIR($s[2]) || !($s[2] & 06000);
}

sub changed {
  my ($p, $mtime, $since, $wait) = @_;
  my ($parent) = $p =~ m{^(.*)/}s;
  $parent = '.' unless defined $parent;
  if (!defined $since) {
    my $own = $seen{$p};
    return if $own && ($own->[0] == $mtime || $own->[0] > $mtime && $mtime >= 0 && now() - $own->[1] < 2);
    $since = now();
  }
  # a watcher looks at the file when it is woken, so not before the kernel in here has the new one
  my $here = sub { $mtime >= 0 ? state_of($p) : lstat $p ? 0 : -1 };
  if ($here->() != $mtime) {
    # reading the folder makes it look at the entries again; once for all files of a checkout
    if (now() - ($looked{$parent} || 0) > 0.04) {
      if (opendir my $h, $parent) { readdir $h }
      $looked{$parent} = now();
    }
    if ($here->() != $mtime && now() - $since < 1.5) {
      $wait = $wait ? 2 * $wait : 0.05;
      $wait = 0.4 if $wait > 0.4;
      $again{$p} = [$mtime, $since, now() + $wait, $wait];
      return;
    }
  }
  delete $again{$p};
  my $woken = $mtime < 0 ? $parent : $p;
  own_events();
  wake($woken);
  own_events($woken);
}

my $buf = '';
while (1) {
  my $r = '';
  vec($r, 0, 1) = 1;
  vec($r, $in, 1) = 1 if $in >= 0;
  select($r, undef, undef, %again ? 0.05 : undef);
  own_events();
  for my $p (keys %again) {
    my ($mtime, $since, $at, $wait) = @{$again{$p}};
    changed($p, $mtime, $since, $wait) if now() >= $at;
  }
  if (vec($r, 0, 1)) {
    my $n = sysread STDIN, $buf, 65536, length $buf;
    exit if defined $n && $n == 0 || !defined $n && !$!{EINTR};
    while ($buf =~ s/^(.)(-?\d+) ([^\0]*)\0//s) {
      my ($op, $ns, $p) = ($1, $2, $3);
      if ($op eq 'w') { watch($p) }
      else { delete $again{$p}; changed($p, $op eq 'x' ? -1 : $ns) }
    }
  }
  %looked = () if !%again;
  if (keys %seen > 5000) {
    my $old = now() - 10;
    delete @seen{grep { $seen{$_}[1] < $old } keys %seen};
  }
}
`
