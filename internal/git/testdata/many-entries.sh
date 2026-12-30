# The other action keeps these from running the hooks again.
export GIT_REFLOG_ACTION=own
i=0
while [ $i -lt 120 ]; do
	i=$((i + 1))
	git reset -q --soft HEAD
done
git commit -q --allow-empty -m own
